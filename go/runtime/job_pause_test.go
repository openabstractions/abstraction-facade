package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	request "github.com/openabstractions/abstraction-download/go/abstraction/download/request"
	downloadserve "github.com/openabstractions/abstraction-download/go/serve"
	"github.com/openabstractions/abstraction-facade/go/client"
	identity "github.com/openabstractions/abstraction-identity"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	rightsclient "github.com/openabstractions/abstraction-rights/go/client"
	rightsenforce "github.com/openabstractions/abstraction-rights/go/service/enforce"
)

// slowBody reads a file at about 400 KB/s, so a pause lands mid-transfer.
type slowBody struct{ *bytes.Reader }

func (s slowBody) Read(p []byte) (int, error) {
	time.Sleep(40 * time.Millisecond)
	return s.Reader.Read(p[:min(len(p), 16<<10)])
}

// pauseOrigin serves files slowly with an ETag and Range, and records each
// request's Range header and the bytes it served per path.
type pauseOrigin struct {
	files  map[string][]byte
	mu     sync.Mutex
	ranges map[string][]string
	served map[string]int64
}

func (o *pauseOrigin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	body, ok := o.files[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	o.mu.Lock()
	o.ranges[name] = append(o.ranges[name], r.Header.Get("Range"))
	o.mu.Unlock()
	w.Header().Set("ETag", `"`+name+`"`)
	http.ServeContent(countingWriter{w, o, name}, r, name, time.Time{}, slowBody{bytes.NewReader(body)})
}

func (o *pauseOrigin) bytesServed(name string) int64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.served[name]
}

func (o *pauseOrigin) requests(name string) []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.ranges[name]...)
}

type countingWriter struct {
	http.ResponseWriter
	o    *pauseOrigin
	name string
}

func (c countingWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.o.mu.Lock()
	c.o.served[c.name] += int64(n)
	c.o.mu.Unlock()
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
	return n, err
}

// TestPauseAndResumeReachTheUnit runs the runtime's own start, registry,
// generated job schema and download execution (abstraction-job JOB-A21).
// Pausing a group's head stops every member, the moving one included, and
// each reads intent:paused; resuming through another member moves them on,
// and the moving file continues from the bytes it kept. Mixed kinds, a unit
// with no pausable kind and a cancel-intended job are held at the provider by
// abstraction-job TestPauseAndResumeKeepToPausableKinds: this runtime's
// executor serves one kind.
func TestPauseAndResumeReachTheUnit(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("Program proof unavailable on current shared transport")
	}
	body := func(n int, seed byte) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(i*7) ^ seed
		}
		return b
	}
	origin := &pauseOrigin{files: map[string][]byte{"big.bin": body(2<<20, 1), "small-1.bin": body(1<<20, 2), "small-2.bin": body(1<<20, 3)},
		ranges: map[string][]string{}, served: map[string]int64{}}
	server := httptest.NewServer(origin)
	defer func() { server.CloseClientConnections(); server.Close() }()

	o := jobOptions(t)
	o.JobExecutor = downloadserve.HTTPExecution{}
	// Every operator call is permitted here; TestPauseAndResumeAreDecidedByTheCancelRule
	// holds the rule.
	o.JobMethodPolicy = func(context.Context, *identity.Peer, string, string) error { return nil }
	_, stop := runJobRuntime(t, o)
	defer stop()
	ctx, cancel := testContext(t)
	defer cancel()
	m := fixtureMachine(t, o.Endpoint)
	jobs, err := m.ResolveService(ctx, client.JobAcceptanceContract, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	window, err := api.NewRecoverableAcceptanceClient(jobs.Transport()).WithContext(ctx).GetHistoryWindow()
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"big.bin", "small-1.bin", "small-2.bin"}
	set := api.JobSet{Group: true, Label: "Paused model"}
	for _, name := range names {
		b := origin.files[name]
		spec := request.Encode(&request.Request{Artifact: request.Artifact{Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(b)), Size: int64(len(b))},
			Sources: []request.Source{{Scheme: "http", Locator: server.URL + "/" + name}}})
		set.Members = append(set.Members, api.SetMember{Submission: api.Submission{Identity: api.RequestIdentity{Key: name, HistoryEpoch: window.HistoryEpoch}, Kind: "download", Spec: spec}})
	}
	accepted, err := api.NewRecoverableAcceptanceClient(jobs.Transport()).WithContext(ctx).SubmitSet(set)
	if err != nil || accepted.Outcome != api.AcceptanceOutcomeAccepted || len(accepted.Receipts) != 3 {
		t.Fatalf("submit set: %+v %v", accepted, err)
	}
	byName := map[string]api.Receipt{}
	head := accepted.Receipts[0].OperationID
	for _, r := range accepted.Receipts {
		byName[r.Identity.Key] = r
		head = min(head, r.OperationID)
	}
	observe := func(name string) api.OperationSnapshot {
		t.Helper()
		v, err := api.NewOperationControlClient(jobs.Transport()).WithContext(ctx).ObserveWork(byName[name].Identity)
		if err != nil || v.Snapshot == nil {
			t.Fatalf("observe %s: %+v %v", name, v, err)
		}
		return *v.Snapshot
	}
	until := func(what string, check func() bool) {
		t.Helper()
		for !check() {
			select {
			case <-ctx.Done():
				t.Fatalf("timed out waiting for %s", what)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	operatorClient, err := m.ResolveJobOperator(ctx, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	jobBinding, err := m.ResolveService(ctx, client.JobOperatorContract, client.Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	operator := api.NewJobOperatorClient(jobBinding.Transport().WithContext(ctx))

	until("the big file under way", func() bool { return origin.bytesServed("big.bin") >= 512<<10 })
	if v, err := operator.PauseOperation(head); err != nil || v.Outcome != api.OperatorIntentOutcomeRequested {
		t.Fatalf("pause the head: %+v %v", v, err)
	}
	until("every member reads paused", func() bool {
		for _, name := range names {
			if s := observe(name); s.Waiting != "intent:paused" {
				return false
			}
		}
		return true
	})
	// The transfer stops: no byte leaves the origin across two sweeps.
	var still int64
	until("the transfer stops", func() bool {
		before := origin.bytesServed("big.bin")
		time.Sleep(2500 * time.Millisecond)
		still = origin.bytesServed("big.bin")
		return still == before
	})
	if still >= int64(len(origin.files["big.bin"])) {
		t.Fatalf("the big file finished before the pause took: %d bytes", still)
	}
	for _, name := range names {
		if s := observe(name); s.State == api.WorkStateComplete || s.State == api.WorkStateCancelled || s.State == api.WorkStateFailed {
			t.Fatalf("%s ended while paused: %+v", name, s)
		}
	}
	tree, err := operatorClient.WithContext(ctx).ReadAccountUnit(head)
	if err != nil || tree.Outcome != api.ObservationOutcomeObserved || len(tree.Nodes) != 3 {
		t.Fatalf("read the unit: %+v %v", tree, err)
	}
	for _, n := range tree.Nodes {
		if n.Snapshot.Waiting != "intent:paused" {
			t.Fatalf("a unit node reads %q while paused", n.Snapshot.Waiting)
		}
	}
	if v, err := operator.PauseOperation(byName["small-2.bin"].OperationID); err != nil || v.Outcome != api.OperatorIntentOutcomeRequested {
		t.Fatalf("pause a paused unit: %+v %v", v, err)
	}

	if v, err := operator.ResumeOperation(byName["small-1.bin"].OperationID); err != nil || v.Outcome != api.OperatorIntentOutcomeRequested {
		t.Fatalf("resume through a member: %+v %v", v, err)
	}
	until("every member complete", func() bool {
		for _, name := range names {
			if observe(name).State != api.WorkStateComplete {
				return false
			}
		}
		return true
	})
	resumed := false
	for _, r := range origin.requests("big.bin")[1:] {
		var from int64
		if _, err := fmt.Sscanf(r, "bytes=%d-", &from); err == nil && from > 0 {
			resumed = true
		}
	}
	if !resumed {
		t.Fatalf("the big file started over after resume: requests %q", origin.requests("big.bin"))
	}
	var got []byte
	for {
		read, err := api.NewOperationControlClient(jobs.Transport()).WithContext(ctx).ReadResult(byName["big.bin"].Identity, int64(len(got)), 65536)
		if err != nil || read.Chunk == nil {
			t.Fatalf("read the big file at %d: %+v %v", len(got), read, err)
		}
		got = append(got, read.Chunk.Data...)
		if read.Chunk.EOF {
			break
		}
	}
	if !bytes.Equal(got, origin.files["big.bin"]) {
		t.Fatalf("the resumed file differs: %d bytes", len(got))
	}
	if v, err := operator.ResumeOperation(head); err != nil || v.Outcome != api.OperatorIntentOutcomeAlreadyTerminal {
		t.Fatalf("resume a finished unit: %+v %v", v, err)
	}
}

// Pause and Resume are decided by abstraction.job/acceptance.cancel on every
// call, through the runtime's real rights decision, before any record is
// read: a refused call answers alike for a held and an absent id and
// records nothing (abstraction-job JOB-A21).
func TestPauseAndResumeAreDecidedByTheCancelRule(t *testing.T) {
	skipOnMacOS(t, whyListenerLifecycle)
	eachDecider(t, []string{JobCancelAction, JobInventoryAction}, func(t *testing.T, f deciderFixture, o Options) {
		enforce := JobPolicyFromRights(f.decider, JobRightsActions)
		subjects := make(chan rightsclient.Subject, 16)
		o.JobExecutor = downloadserve.HTTPExecution{}
		o.JobMethodPolicy = func(ctx context.Context, peer *identity.Peer, service, method string) error {
			if service != client.JobOperatorContract {
				return nil
			}
			if subject, e := rightsenforce.SubjectFromPeer(peer); e == nil {
				select {
				case subjects <- subject:
				default:
				}
			}
			return enforce(ctx, peer, service, method)
		}
		h, stop := runJobRuntime(t, o)
		defer stop()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// A download held at its origin stays live for the whole test.
		release := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		defer server.Close()
		defer close(release)
		m := fixtureMachine(t, o.Endpoint)
		jobs, err := m.ResolveService(ctx, client.JobAcceptanceContract, client.Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		window, err := api.NewRecoverableAcceptanceClient(jobs.Transport()).WithContext(ctx).GetHistoryWindow()
		if err != nil {
			t.Fatal(err)
		}
		spec := request.Encode(&request.Request{Artifact: request.Artifact{Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("held"))), Size: 4},
			Sources: []request.Source{{Scheme: "http", Locator: server.URL + "/held"}}})
		id := api.RequestIdentity{Key: "held", HistoryEpoch: window.HistoryEpoch}
		accepted, err := api.NewRecoverableAcceptanceClient(jobs.Transport()).WithContext(ctx).Submit(api.Submission{Identity: id, Kind: "download", Spec: spec})
		if err != nil || accepted.Receipt == nil {
			t.Fatalf("submit %+v %v", accepted, err)
		}
		held := accepted.Receipt.OperationID
		jobBinding, err := m.ResolveService(ctx, client.JobOperatorContract, client.Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		operator := api.NewJobOperatorClient(jobBinding.Transport().WithContext(ctx))
		unpaused := func() {
			t.Helper()
			v, err := api.NewOperationControlClient(jobs.Transport()).WithContext(ctx).ObserveWork(id)
			if err != nil || v.Snapshot == nil || v.Snapshot.Waiting == "intent:paused" {
				t.Fatalf("a refused call changed the work: %+v %v", v, err)
			}
		}
		refusedAlike := func(want api.OperatorIntentOutcome) {
			t.Helper()
			for _, call := range []func(string) (api.OperatorIntent, error){operator.PauseOperation, operator.ResumeOperation} {
				a, err1 := call(held)
				b, err2 := call("1-absent")
				ra, _ := json.Marshal(a)
				rb, _ := json.Marshal(b)
				if err1 != nil || err2 != nil || a.Outcome != want || string(ra) != string(rb) {
					t.Fatalf("refused calls %s and %s (%v %v)", ra, rb, err1, err2)
				}
			}
			unpaused()
		}
		refusedAlike(api.OperatorIntentOutcomeForbidden)
		var subject rightsclient.Subject
		select {
		case subject = <-subjects:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		// inventory.read alone does not pause.
		if err := f.policy.Set(subject, JobInventoryAction, JobResource, true); err != nil {
			t.Fatal(err)
		}
		refusedAlike(api.OperatorIntentOutcomeForbidden)
		if err := f.policy.Set(subject, JobCancelAction, JobResource, true); err != nil {
			t.Fatal(err)
		}
		if v, err := operator.PauseOperation(held); err != nil || v.Outcome != api.OperatorIntentOutcomeRequested {
			t.Fatalf("pause under the rule: %+v %v", v, err)
		}
		if v, err := operator.PauseOperation("1-absent"); err != nil || v.Outcome != api.OperatorIntentOutcomeUnknown {
			t.Fatalf("pause an absent id under the rule: %+v %v", v, err)
		}
		if v, err := operator.ResumeOperation(held); err != nil || v.Outcome != api.OperatorIntentOutcomeRequested {
			t.Fatalf("resume under the rule: %+v %v", v, err)
		}
		// A rule revoked between calls refuses the very next call.
		if err := f.policy.Revoke(subject, JobCancelAction, JobResource); err != nil {
			t.Fatal(err)
		}
		refusedAlike(api.OperatorIntentOutcomeForbidden)
		if err := f.policy.Set(subject, JobCancelAction, JobResource, false); err != nil {
			t.Fatal(err)
		}
		refusedAlike(api.OperatorIntentOutcomeForbidden)
		f.outage(t, h)
		refusedAlike(api.OperatorIntentOutcomeUnavailable)
	})
}
