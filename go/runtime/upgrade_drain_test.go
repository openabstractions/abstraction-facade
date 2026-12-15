package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go/client"
	job "github.com/openabstractions/abstraction-job/go"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"
)

const drainFixtureKind = "drain-fixture"

// drainStep is the fixture job's spec: "polite" reaches a checkpoint and lets
// its lease go when the runtime stops; "stuck" is in a step that cannot reach
// one within the drain bound and ignores the stop.
type drainStep struct {
	Step string `json:"step"`
}

type drainCheckpoint struct {
	Done int    `json:"done"`
	By   string `json:"by"`
}

type drainHolding struct {
	id, step string
	epoch    int64
	resumed  drainCheckpoint
}

// drainFixture is one runtime's executor for a long job. Its lease TTL is a
// minute, so only the drain can hand a job over within the test's budget; an
// expiry would take the whole minute.
type drainFixture struct {
	name    string
	out     string
	held    chan drainHolding
	unstuck chan struct{} // the old runtime's stuck step ends when closed
	finish  chan struct{} // the new runtime completes its jobs when closed
	late    chan error    // the stuck step's write after it ended
}

func (*drainFixture) Profile() string { return "drain-fixture-v1" }
func (*drainFixture) Prepare(_, kind string, spec []byte) ([]byte, error) {
	if kind != drainFixtureKind {
		return nil, errors.New("unsupported kind")
	}
	return spec, nil
}

func (f *drainFixture) Serve(ctx context.Context, store job.Store) error {
	var running sync.WaitGroup
	defer running.Wait()
	taken := map[string]bool{}
	for ctx.Err() == nil {
		orphans, _ := store.Orphans()
		for _, record := range orphans {
			if record.Kind != drainFixtureKind || taken[record.ID] || !store.Claimable(record) {
				continue
			}
			held, err := store.Claim(record.ID, f.name, time.Minute)
			if err != nil {
				continue
			}
			taken[record.ID] = true
			running.Add(1)
			go func() {
				defer running.Done()
				f.work(ctx, store, held)
			}()
		}
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Millisecond):
		}
	}
	return nil
}

// complete writes the output inside the record write, so an output exists
// only for a write the store accepted.
func (f *drainFixture) complete(store job.Store, id string, epoch int64, done int) error {
	_, err := store.Update(id, epoch, func(record *job.Record) error {
		if err := os.WriteFile(filepath.Join(f.out, id+"."+f.name), []byte(f.name), 0o600); err != nil {
			return err
		}
		record.State = job.StateComplete
		return record.SetCheckpoint(drainCheckpoint{Done: done, By: f.name})
	})
	return err
}

func (f *drainFixture) work(ctx context.Context, store job.Store, held *job.Record) {
	var step drainStep
	var resumed drainCheckpoint
	if held.DecodeSpec(&step) != nil || held.DecodeCheckpoint(&resumed) != nil {
		return
	}
	epoch := held.Lease.Epoch
	if f.finish != nil { // the new runtime: resume, and finish when told
		f.held <- drainHolding{id: held.ID, step: step.Step, epoch: epoch, resumed: resumed}
		<-f.finish
		f.complete(store, held.ID, epoch, resumed.Done+1)
		return
	}
	reached := drainCheckpoint{Done: resumed.Done + 1, By: f.name}
	if _, err := store.Update(held.ID, epoch, func(record *job.Record) error { return record.SetCheckpoint(reached) }); err != nil {
		return
	}
	f.held <- drainHolding{id: held.ID, step: step.Step, epoch: epoch, resumed: resumed}
	if step.Step == "polite" {
		<-ctx.Done()
		// The stop reaches it between steps: the checkpoint is written, and the
		// lease goes back.
		store.Release(held.ID, epoch)
		return
	}
	<-f.unstuck
	f.late <- f.complete(store, held.ID, epoch, reached.Done+1)
}

// admissionBlocker is an executor whose Prepare holds a Submit inside
// admission until released.
type admissionBlocker struct {
	entered chan struct{}
	release chan struct{}
}

func (*admissionBlocker) Profile() string { return "drain-fixture-v1" }
func (e *admissionBlocker) Prepare(_, kind string, spec []byte) ([]byte, error) {
	if kind != drainFixtureKind {
		return nil, errors.New("unsupported kind")
	}
	select {
	case e.entered <- struct{}{}:
	default:
	}
	<-e.release
	return spec, nil
}
func (*admissionBlocker) Serve(ctx context.Context, _ job.Store) error {
	<-ctx.Done()
	return nil
}

// TestUpgradeDrainWaitsForAdmittedCalls holds the drain bound to the executor
// (RUN-U3): a Submit already inside admission when the runtime stops keeps the
// store's root past JobDrainBound, and a second host gets the root only after
// that call returns.
func TestUpgradeDrainWaitsForAdmittedCalls(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("Program proof unavailable on current shared transport")
	}
	blocker := &admissionBlocker{entered: make(chan struct{}, 1), release: make(chan struct{})}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(blocker.release) }) }
	defer release()

	a := jobOptions(t)
	a.ManagedJobs, a.JobOwner, a.JobExecutor = true, "", blocker
	h, err := Listen(a)
	if err != nil {
		t.Fatal(err)
	}
	serveCtx, stopServe := context.WithCancel(context.Background())
	defer stopServe()
	served := make(chan error, 1)
	go func() { served <- h.Serve(serveCtx) }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := lifecycleClient(t, ctx, a.Endpoint)
	window, err := c.GetHistoryWindow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := json.Marshal(drainStep{Step: "polite"})
	go c.Submit(ctx, api.Submission{Identity: api.RequestIdentity{Key: "drain-admitted", HistoryEpoch: window.HistoryEpoch}, Kind: drainFixtureKind, Spec: spec})
	select {
	case <-blocker.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the submission never reached Prepare")
	}

	stopServe()
	h.Close()
	time.Sleep(JobDrainBound + 500*time.Millisecond)
	second := &admissionBlocker{entered: make(chan struct{}, 1), release: make(chan struct{})}
	close(second.release)
	b := jobOptions(t)
	if successor, err := listenJobs(b.JobEndpoint, a.JobRoot, "", "test-owner", nil, second, true); !errors.Is(err, acceptanceprovider.ErrHostActive) {
		if successor != nil {
			successor.Close()
		}
		t.Fatalf("a second host opened the root while an admitted Submit ran past the drain bound: %v", err)
	}

	release()
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the runtime did not stop after the admitted Submit returned")
	}
	successor, err := listenJobs(b.JobEndpoint, a.JobRoot, "", "test-owner", nil, second, true)
	if err != nil {
		t.Fatalf("the root stayed held after the admitted Submit returned: %v", err)
	}
	successor.Close()
}

// TestARuntimeStartGivesUpOnALiveHost holds RUN-U3's give-up: a root held by
// a live host that is not stopping fails the job service's start with
// ErrHostActive once jobRootWait passes, neither earlier nor much later.
func TestARuntimeStartGivesUpOnALiveHost(t *testing.T) {
	o := jobOptions(t)
	held, err := acceptanceprovider.AcquireHost(o.JobRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	started := time.Now()
	h, err := listenJobsAfterDrain(o.JobEndpoint, o.JobRoot, "", "test-owner", nil, &admissionBlocker{}, true)
	took := time.Since(started)
	if h != nil {
		h.Close()
	}
	if !errors.Is(err, acceptanceprovider.ErrHostActive) {
		t.Fatalf("start on a held root: %v, want ErrHostActive", err)
	}
	if took < jobRootWait || took > jobRootWait+time.Second {
		t.Fatalf("start gave up after %s, want %s to %s", took, jobRootWait, jobRootWait+time.Second)
	}
}

func drainSubmit(t *testing.T, ctx context.Context, c *client.JobsClient, key, step string) api.Receipt {
	t.Helper()
	window, err := c.GetHistoryWindow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := json.Marshal(drainStep{Step: step})
	result, err := c.Submit(ctx, api.Submission{Identity: api.RequestIdentity{Key: key, HistoryEpoch: window.HistoryEpoch}, Kind: drainFixtureKind, Spec: spec})
	if err != nil || result.Receipt == nil {
		t.Fatalf("submit %s: %+v %v", key, result, err)
	}
	return *result.Receipt
}

func drainHeld(t *testing.T, held chan drainHolding, n int) map[string]drainHolding {
	t.Helper()
	got := map[string]drainHolding{}
	for len(got) < n {
		select {
		case h := <-held:
			got[h.step] = h
		case <-t.Context().Done():
			t.Fatalf("%d of %d jobs held before the test ended", len(got), n)
		}
	}
	return got
}

// TestUpgradeDrainHandsLeasesOverByEpoch stands two runtimes from temporary
// folders on one job store for the installed runtime and its replacement
// (serve CONTRACT.md RUN-U3, abstraction-job JOB-R9). The replacement starts
// while its predecessor drains. A polite job reaches a checkpoint inside the
// drain; a stuck one does not. Both complete under the replacement at the next
// epoch, from the checkpoint the predecessor proved, with one output each, and
// the stuck step's late write at its old epoch is refused.
func TestUpgradeDrainHandsLeasesOverByEpoch(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("Program proof unavailable on current shared transport")
	}
	out := t.TempDir()
	old := &drainFixture{name: "old", out: out, held: make(chan drainHolding, 2), unstuck: make(chan struct{}), late: make(chan error, 1)}
	replacement := &drainFixture{name: "new", out: out, held: make(chan drainHolding, 2), finish: make(chan struct{})}
	var unstickOnce, finishOnce sync.Once
	unstick := func() { unstickOnce.Do(func() { close(old.unstuck) }) }
	finish := func() { finishOnce.Do(func() { close(replacement.finish) }) }
	defer unstick()
	defer finish()

	a := jobOptions(t)
	a.ManagedJobs, a.JobOwner, a.JobExecutor = true, "", old
	// The predecessor reports when its drain bound, and not its executor,
	// ended the drain.
	lapsed := make(chan struct{})
	var lapseOnce sync.Once
	a.OnError = func(err error) {
		if errors.Is(err, errJobDrainLapsed) {
			lapseOnce.Do(func() { close(lapsed) })
		}
	}
	_, stopOld := runJobRuntime(t, a)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := lifecycleClient(t, ctx, a.Endpoint)
	receipts := map[string]api.Receipt{
		"polite": drainSubmit(t, ctx, c, "drain-polite", "polite"),
		"stuck":  drainSubmit(t, ctx, c, "drain-stuck", "stuck"),
	}
	before := drainHeld(t, old.held, 2)

	// The upgrade: the installed runtime stops, and its replacement starts on
	// the same store while the predecessor still drains.
	oldDone := make(chan struct{})
	go func() { defer close(oldDone); stopOld() }()
	b := jobOptions(t)
	b.ManagedJobs, b.JobOwner, b.JobExecutor, b.JobRoot = true, "", replacement, a.JobRoot
	_, stopNew := runJobRuntime(t, b)
	defer stopNew()
	// The stuck step is still stuck here, so the handover cannot have
	// waited for it: the drain bound ended the predecessor's drain.
	after := drainHeld(t, replacement.held, 2)
	select {
	case <-lapsed:
	case <-t.Context().Done():
		t.Fatal("the predecessor never reported its drain bound lapsing")
	}
	select {
	case <-oldDone:
	case <-t.Context().Done():
		t.Fatal("the stopped runtime never ended with its stuck step still running")
	}
	for step, h := range after {
		was := before[step]
		if h.epoch != was.epoch+1 {
			t.Errorf("%s: replacement holds epoch %d, predecessor held %d", step, h.epoch, was.epoch)
		}
		if h.resumed.Done != 1 || h.resumed.By != "old" {
			t.Errorf("%s: replacement resumed from %+v, not the predecessor's checkpoint", step, h.resumed)
		}
	}

	// The stuck step ends while the replacement holds its job: its write at
	// the old epoch is refused, and it leaves no output.
	unstick()
	select {
	case err := <-old.late:
		if !errors.Is(err, job.ErrStaleEpoch) {
			t.Fatalf("old runtime's write at epoch %d: %v, want stale epoch", before["stuck"].epoch, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stuck step never wrote")
	}
	finish()
	r := lifecycleClient(t, ctx, b.Endpoint)
	window, err := r.GetHistoryWindow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for step, receipt := range receipts {
		snapshot := lifecycleObserve(t, ctx, r, api.RequestIdentity{Key: "drain-" + step, HistoryEpoch: window.HistoryEpoch}, true)
		if snapshot.State.String() != "complete" || snapshot.Receipt.OperationID != receipt.OperationID || snapshot.Receipt.LogicalOwner != receipt.LogicalOwner {
			t.Errorf("%s: %+v, want complete under receipt %+v", step, snapshot, receipt)
		}
	}
	outputs, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 2 {
		t.Fatalf("%d outputs, want one per job", len(outputs))
	}
	for _, entry := range outputs {
		if filepath.Ext(entry.Name()) != ".new" {
			t.Errorf("output %s was not written by the replacement", entry.Name())
		}
	}
}
