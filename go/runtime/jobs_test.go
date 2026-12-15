package runtime

import (
	"context"
	"errors"
	"fmt"
	logstore "github.com/openabstractions/abstraction-logging/go/service/store"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"github.com/openabstractions/abstraction-facade/go/client"
	"github.com/openabstractions/abstraction-facade/go/resolution"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"
)

// jobOptions selects the job runtime fixture. On macOS it uses the isolated
// XPC names xpctest.Main owns, where a caller is proven to program level.
func jobOptions(t *testing.T) Options {
	t.Helper()
	return newJobOptions(t, true)
}

// socketJobOptions selects the same fixture on the platform's stream
// transport, for a test that drives raw connections. On macOS that is AF_UNIX.
func socketJobOptions(t *testing.T) Options {
	t.Helper()
	return newJobOptions(t, false)
}

func newJobOptions(t *testing.T, xpc bool) Options {
	t.Helper()
	dir, err := os.MkdirTemp("", "oa-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	endpoint := func(name string) string {
		if endpoint, ok := xpcFixtureEndpoint(name); ok && xpc {
			return endpoint
		}
		if runtime.GOOS == "windows" {
			return fmt.Sprintf(`\\.\pipe\oa-jobs-runtime-%d-%s`, time.Now().UnixNano(), name)
		}
		return filepath.Join(dir, name+".sock")
	}
	return Options{Endpoint: endpoint("runtime"), LogEndpoint: endpoint("log"), ConfigEndpoint: endpoint("config"), JobEndpoint: endpoint("job"), JobRoot: filepath.Join(dir, "private"), JobOwner: "test-runtime-owner", Sink: sink{records: make(chan logstore.Record, 8)}}
}

func TestJobConstructorEnablesCanonicalSubjectsUnderRetainedHost(t *testing.T) {
	o := jobOptions(t)
	t.Logf("job endpoint %s", o.JobEndpoint)
	h, err := listenJobs(o.JobEndpoint, o.JobRoot, o.JobOwner, "test-account", nil, nil, false)
	if afUnixOnDarwin(o.JobEndpoint) {
		if h != nil {
			h.Close()
			t.Fatal("an AF_UNIX job listener started on macOS")
		}
		assertPIDRefusal(t, err)
		lease, err := acceptanceprovider.AcquireHost(o.JobRoot)
		if err != nil {
			t.Fatal("refused listener leaked its host lease", err)
		}
		defer lease.Close()
	} else {
		if err != nil {
			t.Fatal(err)
		}
		if other, err := acceptanceprovider.AcquireHost(o.JobRoot); err == nil {
			other.Close()
			h.Close()
			t.Fatal("constructor lost retained host lease")
		}
		if err = h.Close(); err != nil {
			t.Fatal(err)
		}
	}
	p, err := acceptanceprovider.Open(o.JobRoot, o.JobOwner)
	if err != nil {
		t.Fatal(err)
	}
	window, err := p.Bind("legacy").GetHistoryWindow()
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Bind("legacy").Submit(api.Submission{Identity: api.RequestIdentity{Key: "unconfigured-default", HistoryEpoch: window.HistoryEpoch}, Kind: "fixture", Spec: []byte(`{}`)})
	if err != nil || got.Outcome != api.AcceptanceOutcomeUnknown {
		t.Fatal("constructor did not activate default admission fence", got, err)
	}
}

func runJobRuntime(t *testing.T, o Options) (*Host, func()) {
	t.Helper()
	h, err := Listen(o)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			h.Close()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(5 * time.Second):
				t.Error("runtime did not drain")
			}
		})
	}
	t.Cleanup(stop)
	return h, stop
}

func resolveJobs(t *testing.T, endpoint string) wire.ResolveResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	v, err := resolution.NewClient(endpoint, time.Second).Resolve(ctx, wire.ResolveRequest{Capability: "abstraction.job", Contracts: []string{"abstraction.job/acceptance@1"}, Guarantees: []string{acceptanceprovider.GuaranteeServiceRestart}, Scope: wire.ScopeLocal})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

type loseRuntimeReply struct{ transport listen.FrameClient }

func (l loseRuntimeReply) ExchangeFrame(frame []byte) ([]byte, error) {
	if _, err := l.transport.ExchangeFrame(frame); err != nil {
		return nil, err
	}
	return nil, errors.New("acceptance reply lost")
}

func TestRuntimeJobCallerChild(t *testing.T) {
	endpoint := os.Getenv("OA_JOB_RUNTIME_ENDPOINT")
	if endpoint == "" {
		return
	}
	resolved := resolveJobs(t, endpoint)
	if resolved.Status != wire.ResolutionStatusResolved {
		t.Fatal(resolved)
	}
	c := api.NewRecoverableAcceptanceClient(listen.FrameClient{Endpoint: resolved.Reference.Endpoint, Server: fixtureServer(resolved.Reference.Endpoint), Timeout: time.Second, MaxFrame: acceptanceprovider.MaxFrameBytes})
	v, err := c.Reconcile(api.RequestIdentity{Key: os.Getenv("OA_JOB_KEY"), HistoryEpoch: os.Getenv("OA_JOB_EPOCH")})
	if err != nil || v.Outcome.String() != "accepted" || v.Receipt == nil || v.Receipt.OperationID != os.Getenv("OA_JOB_OPERATION") {
		t.Fatalf("restarted caller: %+v %v", v, err)
	}
}

func TestRuntimeResolvedJobRestart(t *testing.T) {
	skipOnMacOS(t, whyListenerLifecycle)
	o := jobOptions(t)
	_, stop := runJobRuntime(t, o)
	resolved := resolveJobs(t, o.Endpoint)
	if resolved.Status != wire.ResolutionStatusResolved || resolved.Reference.Provider != o.JobOwner || resolved.Reference.Endpoint != o.JobEndpoint {
		t.Fatal(resolved)
	}
	for _, g := range acceptanceprovider.Guarantees() {
		found := false
		for _, actual := range resolved.Reference.Guarantees {
			if actual == g {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing actual guarantee %s", g)
		}
	}
	transport := listen.FrameClient{Endpoint: resolved.Reference.Endpoint, Server: fixtureServer(resolved.Reference.Endpoint), Timeout: time.Second, MaxFrame: acceptanceprovider.MaxFrameBytes}
	c := api.NewRecoverableAcceptanceClient(transport)
	window, err := c.GetHistoryWindow()
	if err != nil {
		t.Fatal(err)
	}
	id := api.RequestIdentity{Key: "saved-before-send", HistoryEpoch: window.HistoryEpoch}
	c = api.NewRecoverableAcceptanceClient(loseRuntimeReply{transport})
	_, err = c.Submit(api.Submission{Identity: id, Kind: "download", Spec: []byte(`{"source":"test"}`), RequiredGuarantees: []string{acceptanceprovider.GuaranteeServiceRestart}})
	if err == nil {
		t.Fatal("expected lost reply")
	}
	// Test-side evidence inspects the private provider state; the child only
	// receives the saved identity and resolved service endpoint, never this root.
	paths, err := filepath.Glob(filepath.Join(o.JobRoot, "jobs", "*.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("one job: %v %v", paths, err)
	}
	operation := strings.TrimSuffix(filepath.Base(paths[0]), ".json")
	stop()
	_, _ = runJobRuntime(t, o)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestRuntimeJobCallerChild$")
	cmd.Env = append(os.Environ(), "OA_JOB_RUNTIME_ENDPOINT="+o.Endpoint, "OA_JOB_KEY="+id.Key, "OA_JOB_EPOCH="+id.HistoryEpoch, "OA_JOB_OPERATION="+operation)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("new caller process: %v %s", err, output)
	}
	paths, _ = filepath.Glob(filepath.Join(o.JobRoot, "jobs", "*.json"))
	if len(paths) != 1 {
		t.Fatal("restart duplicated job")
	}
}

func TestRuntimeJobsOptionalAndDenied(t *testing.T) {
	skipOnMacOS(t, whyListenerLifecycle)
	for _, configured := range []bool{false, true} {
		t.Run(fmt.Sprint(configured), func(t *testing.T) {
			o := jobOptions(t)
			o.JobPolicy = func(*identity.Peer) bool { return false }
			if !configured {
				o.JobRoot = ""
				o.JobOwner = ""
				o.JobEndpoint = ""
			}
			_, _ = runJobRuntime(t, o)
			r := resolveJobs(t, o.Endpoint)
			want := wire.ResolutionStatusUnavailable
			if configured {
				want = wire.ResolutionStatusForbidden
			}
			if r.Status != want {
				t.Fatal(r)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			m := fixtureMachine(t, o.Endpoint)
			if _, err := m.ResolveLoggingSink(ctx, client.Requirements{}); err != nil {
				t.Fatal(err)
			}
			if _, err := m.ResolveConfigReader(ctx, client.Requirements{}); err != nil {
				t.Fatal(err)
			}
			if configured {
				c := api.NewRecoverableAcceptanceClient(listen.FrameClient{Endpoint: o.JobEndpoint, Server: fixtureServer(o.JobEndpoint), Timeout: time.Second, MaxFrame: acceptanceprovider.MaxFrameBytes})
				v, err := c.Submit(api.Submission{Identity: api.RequestIdentity{Key: "denied", HistoryEpoch: "claimed-epoch"}, Kind: "download", Spec: []byte(`{}`)})
				if err != nil || v.Outcome.String() != "forbidden" {
					t.Fatalf("direct denial: %+v %v", v, err)
				}
				files, err := os.ReadDir(filepath.Join(o.JobRoot, "acceptance", "requests"))
				if err != nil || len(files) != 0 {
					t.Fatalf("denied request changed state: %v %v", files, err)
				}
			}
		})
	}
}

func TestRuntimeJobsReadinessBeforeDrain(t *testing.T) {
	skipOnMacOS(t, whyListenerLifecycle)
	o := jobOptions(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var block atomic.Bool
	var enterOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	o.JobPolicy = func(*identity.Peer) bool {
		if block.CompareAndSwap(true, false) {
			enterOnce.Do(func() { close(entered) })
			<-release
		}
		return true
	}
	h, _ := runJobRuntime(t, o)
	r := resolveJobs(t, o.Endpoint)
	if r.Status != wire.ResolutionStatusResolved {
		t.Fatal(r)
	}
	block.Store(true)
	done := make(chan error, 1)
	go func() {
		c := api.NewRecoverableAcceptanceClient(listen.FrameClient{Endpoint: o.JobEndpoint, Server: fixtureServer(o.JobEndpoint), Timeout: time.Second, MaxFrame: acceptanceprovider.MaxFrameBytes})
		_, err := c.GetHistoryWindow()
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("policy not entered")
	}
	h.jobs.Close()
	r = resolveJobs(t, o.Endpoint)
	if r.Status != wire.ResolutionStatusNotReady {
		t.Fatalf("closed admission still ready: %+v", r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := fixtureMachine(t, o.Endpoint).ResolveConfigReader(ctx, client.Requirements{}); err != nil {
		t.Fatal(err)
	}
	unblock()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("request did not stop")
	}
}

func TestRuntimeJobConfigurationPair(t *testing.T) {
	o := jobOptions(t)
	o.JobOwner = ""
	if h, err := Listen(o); err == nil {
		h.Close()
		t.Fatal("accepted partial job configuration")
	}
}

func TestRuntimeJobLogicalOwnerReadsAlreadyOpenManagedProvider(t *testing.T) {
	if new(Host).JobLogicalOwner() != "" {
		t.Fatal("host without Jobs invented an owner")
	}
	root := t.TempDir()
	p, err := acceptanceprovider.OpenManaged(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := &Host{jobs: &jobHost{provider: p}}
	owner := h.JobLogicalOwner()
	if owner == "" || owner != p.LogicalOwner() {
		t.Fatal("host exposed a different provider owner")
	}
	restarted, err := acceptanceprovider.OpenManaged(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := (&Host{jobs: &jobHost{provider: restarted}}).JobLogicalOwner(); got != owner {
		t.Fatal("managed restart changed logical-owner scope")
	}
}

func TestRuntimeJobConnectionBoundAndClose(t *testing.T) {
	// A connection still sending its request holds no place; what bounds
	// one caller's many half-sent requests is its charge for unread
	// connections, which the branch 091/declared-waits brings.
	o := socketJobOptions(t)
	if assertDarwinNativeSocketRefusal(t, o) {
		return
	}
	entered, free := make(chan struct{}, 128), make(chan struct{}, 128)
	stop := make(chan struct{})
	var stopOnce sync.Once
	release := func() { stopOnce.Do(func() { close(stop) }) }
	defer release()
	// Once a place frees, decisions pass: one call may take several.
	var holding, passing atomic.Bool
	o.JobPolicy = func(*identity.Peer) bool {
		if !holding.Load() || passing.Load() {
			return true
		}
		entered <- struct{}{}
		select {
		case <-free:
		case <-stop:
		}
		return true
	}
	h, _ := runJobRuntime(t, o)
	ctx, cancel := testContext(t)
	defer cancel()
	holding.Store(true)
	ended := make(chan error, 128)
	// Each call on a connection of its own, so all reach the host at once.
	call := func() {
		go func() {
			transport := listen.FrameClient{Endpoint: o.JobEndpoint, Server: fixtureServer(o.JobEndpoint), MaxFrame: acceptanceprovider.MaxFrameBytes,
				Dialer: func(context.Context, string) (net.Conn, error) { return listen.Dial(o.JobEndpoint) }}
			_, err := api.NewRecoverableAcceptanceClient(transport).GetHistoryWindow()
			ended <- err
		}()
	}
	places := cap(h.jobs.slots)
	for range places {
		call()
	}
	for i := range places {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatalf("%d of %d calls were dispatched", i, places)
		}
	}
	// The next call is whole and waits in the line: it is dispatched when a
	// place frees, and not before.
	call()
	select {
	case <-entered:
		t.Fatalf("a call past the %d places was dispatched while all were held", places)
	case err := <-ended:
		t.Fatalf("a call ended before a place freed: %v", err)
	default:
	}
	passing.Store(true)
	free <- struct{}{}
	// The freed call and the one that waited in the line both run to their end.
	for i := range 2 {
		select {
		case err := <-ended:
			if err != nil {
				t.Fatalf("call %d after a place freed: %v", i, err)
			}
		case <-ctx.Done():
			t.Fatal("the call that waited in the line did not run after a place freed")
		}
	}
	// Closing the job host ends the running calls and one still arriving.
	passing.Store(false)
	call()
	h.jobs.Close()
	release()
	for i := range places {
		select {
		case <-ended:
		case <-ctx.Done():
			t.Fatalf("%d of %d calls ended when the job host closed", i, places)
		}
	}
}

// Opt-in outside C++ consumer test. Its executable has its own owner+program
// scope; it never borrows the Go test client's identity namespace.
func TestRuntimeCppJobProbe(t *testing.T) {
	probe := os.Getenv("OA_CPP_JOB_PROBE")
	if probe == "" {
		t.Skip("set OA_CPP_JOB_PROBE to the built outside C++ consumer")
	}
	o := jobOptions(t)
	_, stop := runJobRuntime(t, o)
	const key = "cpp-caller-owned-key"
	var original *api.Receipt
	for attempt := 0; attempt < 3; attempt++ {
		if attempt == 2 {
			stop()
			_, stop = runJobRuntime(t, o)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		output, err := exec.CommandContext(ctx, probe, "--runtime", o.Endpoint, "--jobs", key).CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("C++ attempt %d: %v\n%s", attempt, err, output)
		}
		result, err := api.Decode(output)
		if err != nil || result.Outcome.String() != "accepted" || result.Receipt == nil {
			t.Fatalf("C++ receipt: %+v %v\n%s", result, err, output)
		}
		r := result.Receipt
		if r.Identity.Key != key {
			t.Fatalf("caller key changed: %+v", r)
		}
		if err := api.ValidateResult(*result, r.Identity, o.JobOwner); err != nil {
			t.Fatal(err)
		}
		if original == nil {
			original = r
		} else if r.Identity != original.Identity || r.OperationID != original.OperationID || r.LogicalOwner != original.LogicalOwner {
			t.Fatalf("duplicate/restart receipt changed: %+v vs %+v", r, original)
		}
		paths, err := filepath.Glob(filepath.Join(o.JobRoot, "jobs", "*.json"))
		if err != nil || len(paths) != 1 || strings.TrimSuffix(filepath.Base(paths[0]), ".json") != r.OperationID {
			t.Fatalf("C++ admitted duplicate/wrong job: %v %v", paths, err)
		}
	}
	t.Log("outside C++ resolution, submit and reconcile preserved one operation across repeated calls and runtime restart")
}
