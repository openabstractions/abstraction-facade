// Package oatest starts a real OpenAbstractions runtime in process for an
// adopter's tests: the facade runtime host with its registry, rights, config
// and logging endpoints, a router to one OpenAI-compatible upstream, an
// inference provider on its local and remote placements, an applications
// service and a job executor that completes or cancels each job. Every
// endpoint is private to the test process, and a program is admitted by its
// canonical path. Nothing here reaches an installed runtime.
//
// An adopter imports it from the published abstraction-facade/go module at
// the core version it pins.
package oatest

import (
	"context"
	"errors"
	"fmt"
	logstore "github.com/openabstractions/abstraction-logging/go/service/store"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	facaderuntime "github.com/openabstractions/abstraction-facade/go/runtime"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
	"github.com/openabstractions/abstraction-identity/testisolation/personfolders"
	inference "github.com/openabstractions/abstraction-inference/go"
	jobwire "github.com/openabstractions/abstraction-inference/go/abstraction/inference/job"
	inferenceservice "github.com/openabstractions/abstraction-inference/go/service"
	job "github.com/openabstractions/abstraction-job/go"
	acceptance "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"

	router "github.com/openabstractions/abstraction-router/go"
	storage "github.com/openabstractions/abstraction-storage/go"
)

// Secret is the credential the router sends upstream. A test asserts that it
// never reaches an adopter.
const Secret = "fixture-secret"

// Config names the runtime's endpoints and its admitted programs.
type Config struct {
	RuntimeEndpoint, LogEndpoint, ConfigEndpoint   string
	RouterEndpoint, InferenceEndpoint, JobEndpoint string
	ApplicationsEndpoint                           string
	// JobRoot is the job store's folder.
	JobRoot string
	// JobMethodPolicy supplies an optional native admission fault seam.
	JobMethodPolicy acceptanceprovider.MethodPolicy
	// RouterPolicy decides each router operation of an admitted program when
	// set, as the runtime's rights decide it; nil permits them.
	RouterPolicy func(ctx context.Context, peer *identity.Peer, action, resource string) error
	// Allowed lists the program paths the runtime admits.
	Allowed []string
	// Prepares counts executor preparations when set.
	Prepares *atomic.Int64
	// ExecutorEnabled holds the executor back while false; nil runs it.
	ExecutorEnabled *atomic.Bool
	// Upstream is the base URL of the OpenAI-compatible model server.
	Upstream string
	// UpstreamHost, when set, is the router host that serves Upstream in
	// place of the hosted "fixture" server.
	UpstreamHost *router.Host
	// Hosts are further model servers the router routes to beside
	// Upstream, such as a native provider's declared set; the inference
	// provider may not complete on them.
	Hosts []*router.Host
	// LocalHTTP supplies the fixture's checked transport for a selected local
	// model server. A test can bind it to the exact server it started.
	LocalHTTP func(context.Context, *router.Host) (*http.Client, error)
	// CompletePolicy is an optional additional host permission for callers.
	CompletePolicy func(inference.Subject, string) bool
	// Storage supplies a private content store.
	Storage *storage.ContentStore
	// Record receives each inference record when set.
	Record func(inference.Record)
	// Applications maps a program path to the one application it sees.
	Applications map[string]string
	// RouteJobs admits a job only when the runtime's router routes its model
	// for its profile, and refuses it otherwise with invalid
	// host:router:<verdict>, the inference job executor's refusal
	// (abstraction-inference provider.pick).
	RouteJobs bool
}

// Main runs an adopter's tests with the person's per-user folders inside a
// temporary folder, so a started runtime never writes the account's own
// folders. Call it from TestMain: os.Exit(oatest.Main(m)).
func Main(m *testing.M) int { return personfolders.Main(m) }

var endpointCount atomic.Uint64

// Endpoint names a private local endpoint from the process id and a counter.
func Endpoint(name string) string {
	return listen.Endpoint(fmt.Sprintf("oatest-%d-%d-%s", os.Getpid(), endpointCount.Add(1), name))
}

// NewConfig gives every endpoint of a Config a fresh private name.
func NewConfig(name string) Config {
	return Config{
		RuntimeEndpoint: Endpoint(name + "-runtime"), LogEndpoint: Endpoint(name + "-log"),
		ConfigEndpoint: Endpoint(name + "-config"), RouterEndpoint: Endpoint(name + "-router"),
		InferenceEndpoint: Endpoint(name + "-inference"), JobEndpoint: Endpoint(name + "-jobs"),
		ApplicationsEndpoint: Endpoint(name + "-applications"),
	}
}

// Program is the canonical form of a program path, as the runtime sees a peer.
func Program(path string) string {
	return identity.CanonicalProgramPath(filepath.Clean(path))
}

// Runtime is a started runtime.
type Runtime struct {
	host     *facaderuntime.Host
	provider *inference.Provider
	cancel   context.CancelFunc
	done     chan error
	stopOnce sync.Once
}

// Start serves the runtime until Stop and fails t when it cannot start.
func Start(t testing.TB, cfg Config) *Runtime {
	t.Helper()
	r, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Open starts the runtime and serves it until Stop.
func Open(cfg Config) (*Runtime, error) {
	allowed := map[string]bool{}
	for _, path := range cfg.Allowed {
		allowed[Program(path)] = true
	}
	visible := map[string]string{}
	for path, application := range cfg.Applications {
		visible[Program(path)] = application
	}
	prepares := cfg.Prepares
	if prepares == nil {
		prepares = new(atomic.Int64)
	}
	upstream := router.NewHosted("fixture", cfg.Upstream+"/v1", router.WireOpenAICompatible, "fixture")
	if cfg.UpstreamHost != nil {
		upstream = cfg.UpstreamHost
	}
	r := router.New(append([]*router.Host{upstream}, cfg.Hosts...)...)
	if len(cfg.Hosts) > 0 {
		// The shipped runtime surveys at start; a declared set is routable
		// from the first call.
		r.Survey()
	}
	r.UseCredentials(func(context.Context, string, string, string) (map[string]string, error) {
		return map[string]string{"Authorization": "Bearer " + Secret}, nil
	})
	p, err := inference.New(inference.Config{
		Router:    r,
		LocalHTTP: cfg.LocalHTTP,
		Decide: func(_ context.Context, subject inference.Subject, action, resource string) (string, error) {
			if allowed[Program(subject.Program)] && action == inference.ActionComplete {
				permitted := resource == inference.ResourceHost(upstream.Name)
				if cfg.CompletePolicy != nil {
					permitted = cfg.CompletePolicy(subject, resource)
				}
				if permitted {
					return "permitted", nil
				}
			}
			return "not_granted", nil
		},
		Apply: func(context.Context, inference.Subject, string, string, string) (map[string]string, string) {
			return nil, "applied"
		},
		Record: cfg.Record,
	})
	if err != nil {
		return nil, err
	}
	localHost, err := inferenceservice.ListenForPlacement(cfg.InferenceEndpoint, p, inference.ExecutionThisComputer)
	if err != nil {
		p.Close()
		return nil, err
	}
	remoteEndpoint := cfg.InferenceEndpoint + "-remote"
	remoteHost, err := inferenceservice.ListenForPlacement(remoteEndpoint, p, inference.ExecutionHosted)
	if err != nil {
		localHost.Close()
		p.Close()
		return nil, err
	}
	inferenceHost := &placements{local: localHost, remote: remoteHost}
	applicationsHost, err := newApplications(cfg.ApplicationsEndpoint, visible)
	if err != nil {
		inferenceHost.Close()
		p.Close()
		return nil, err
	}
	policy := func(peer *identity.Peer) bool {
		path, err := peer.Path.AtLeast(listen.Program.Path)
		return err == nil && allowed[Program(path)]
	}
	// The shipped runtime serves chat@3 and chat@4 beside chat@1 and chat@2
	// on both endpoints, and so does this one.
	localHost.ApplicationChatV3, remoteHost.ApplicationChatV3 = true, true
	var servedInference facaderuntime.InferenceService = chat3Placements{placements: inferenceHost, provider: p}
	options := facaderuntime.Options{
		Endpoint: cfg.RuntimeEndpoint, LogEndpoint: cfg.LogEndpoint, ConfigEndpoint: cfg.ConfigEndpoint,
		ConfigWithoutMachine: true, Sink: discardSink{},
		Router: r, RouterEndpoint: cfg.RouterEndpoint,
		RouterPolicy: func(ctx context.Context, peer *identity.Peer, action, resource string) error {
			if !policy(peer) {
				return errors.New("oatest principal refused")
			}
			if cfg.RouterPolicy != nil {
				return cfg.RouterPolicy(ctx, peer, action, resource)
			}
			return nil
		},
		Inference: servedInference, InferenceEndpoint: cfg.InferenceEndpoint, InferenceRemoteEndpoint: remoteEndpoint,
		Applications: applicationsHost, ApplicationsEndpoint: cfg.ApplicationsEndpoint,
		JobRoot: cfg.JobRoot, JobOwner: "oatest-owner", JobEndpoint: cfg.JobEndpoint,
		JobExecutor: jobExecutor(executor{prepares: prepares, enabled: cfg.ExecutorEnabled}, r, cfg.RouteJobs), JobPolicy: policy, JobMethodPolicy: cfg.JobMethodPolicy,
	}
	if cfg.Storage != nil {
		options.Storage, options.StorageEndpoint = cfg.Storage, Endpoint("storage")
		options.StoragePolicy = func(ctx context.Context, peer *identity.Peer, _ string) error {
			if !policy(peer) {
				return errors.New("oatest principal refused")
			}
			return ctx.Err()
		}
		options.StorageWritePolicy, options.StorageWriteLimit = options.StoragePolicy, 20<<20
		options.StorageWriteRecordPath = filepath.Join(filepath.Dir(cfg.JobRoot), "writer-records.json")
	}
	h, err := facaderuntime.Listen(options)
	if err != nil {
		applicationsHost.Close()
		inferenceHost.Close()
		p.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	return &Runtime{host: h, provider: p, cancel: cancel, done: done}, nil
}

// Stop closes the runtime and its inference provider. It runs once, so a test
// can defer it and still stop early before a failure; it reports with Errorf
// and closes the provider even when the runtime does not stop.
func (r *Runtime) Stop(t testing.TB) {
	t.Helper()
	r.stopOnce.Do(func() {
		r.cancel()
		_ = r.host.Close()
		defer func() {
			if err := r.provider.Close(); err != nil {
				t.Errorf("inference provider stopped: %v", err)
			}
		}()
		select {
		case err := <-r.done:
			if err != nil {
				t.Errorf("runtime stopped: %v", err)
			}
		case <-time.After(testBound(t)):
			t.Error("runtime did not stop")
		}
	})
}

type discardSink struct{}

func (discardSink) Write(logstore.Record) error { return nil }

// executor completes each orphaned job, or cancels it when cancellation was
// asked, while enabled.
type executor struct {
	prepares *atomic.Int64
	enabled  *atomic.Bool
}

func (executor) Profile() string { return "oatest-v1" }
func (e executor) Prepare(id, kind string, spec []byte) ([]byte, error) {
	e.prepares.Add(1)
	return append([]byte(nil), spec...), nil
}
func (e executor) ExecutionGuarantees() []string {
	return []string{inference.RecoverableUpstreamGuarantee}
}
func (e executor) RecoveryGuarantees() []string {
	return []string{inference.RecoverableUpstreamGuarantee}
}
func (e executor) PrepareWithGuarantees(id, kind string, spec []byte, required []string) ([]byte, []string, error) {
	work, err := e.Prepare(id, kind, spec)
	return work, append([]string(nil), required...), err
}
func (e executor) Serve(ctx context.Context, store job.Store) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if e.enabled != nil && !e.enabled.Load() {
				continue
			}
			records, _ := store.Orphans()
			for _, record := range records {
				held, err := store.Claim(record.ID, "fixture-worker", time.Second)
				if err != nil {
					continue
				}
				_, _ = store.Update(held.ID, held.Lease.Epoch, func(current *job.Record) error {
					if current.Wants() == job.WantCancel {
						current.State = job.StateCancelled
					} else {
						current.State = job.StateComplete
					}
					return nil
				})
			}
		}
	}
}

// routedExecutor is executor with the inference job executor's admission:
// a job whose model the router does not route for its profile is invalid
// host:router:<verdict>.
type routedExecutor struct {
	executor
	router *router.Router
}

func jobExecutor(e executor, r *router.Router, routed bool) acceptanceprovider.Executor {
	if routed {
		return routedExecutor{executor: e, router: r}
	}
	return e
}

func (e routedExecutor) CheckAdmission(_ context.Context, _, _ string, spec []byte, _ []string) (acceptance.AcceptanceOutcome, string) {
	document, err := jobwire.Decode(spec)
	if err != nil || document.Request == nil {
		return acceptance.AcceptanceOutcomeInvalid, "invalid inference job request"
	}
	profile := router.ProfileVideo
	if document.Request.Profile == jobwire.ProfileImageBatch {
		profile = router.ProfileImage
	}
	d, _, _ := e.router.RouteContext(context.Background(), router.Request{Model: document.Request.Image.Model, Profile: profile})
	if d == nil {
		return acceptance.AcceptanceOutcomeUnavailable, "host:unavailable"
	}
	switch d.Verdict {
	case router.Resident, router.WouldLoad, router.Hosted:
		return acceptance.AcceptanceOutcomeAccepted, ""
	}
	return acceptance.AcceptanceOutcomeInvalid, "host:router:" + d.Verdict
}

// placements serves the shipped runtime's two fixed-placement endpoints.
type placements struct{ local, remote *inferenceservice.Host }

// chat3Placements adds the chat@3 binding used by the shipped runtime.
type chat3Placements struct {
	*placements
	provider *inference.Provider
}

func (h chat3Placements) BindChatV3LogicalOwner(owner string) error {
	return h.provider.BindChatV3LogicalOwner(owner)
}

// Both fixed-placement hosts dispatch the existing chat@2 profile.
func (h *placements) ChatV2Available() bool { return true }

func (h *placements) Serve(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- h.local.Serve(ctx) }()
	go func() { done <- h.remote.Serve(ctx) }()
	err := <-done
	cancel()
	return errors.Join(err, <-done)
}
func (h *placements) Close() error { return errors.Join(h.local.Close(), h.remote.Close()) }

// applications answers Observe with the one application a program sees and
// refuses every change.
type applications struct {
	listener listen.Listener
	visible  map[string]string
	once     sync.Once
}

func newApplications(endpoint string, visible map[string]string) (*applications, error) {
	l, err := listen.Listen(endpoint)
	if err != nil {
		return nil, err
	}
	return &applications{listener: l, visible: visible}, nil
}

func (a *applications) Close() (err error) {
	a.once.Do(func() { err = a.listener.Close() })
	return err
}

func (a *applications) Serve(ctx context.Context) error {
	stop := context.AfterFunc(ctx, func() { _ = a.Close() })
	defer stop()
	for {
		conn, err := a.listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go func() {
			defer conn.Close()
			callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			call, err := listen.ReceiveFramed(callCtx, conn, listen.Program, 1<<20)
			if err != nil {
				return
			}
			defer call.Close()
			peer, err := call.Peer()
			if err != nil || call.Recheck() != nil {
				return
			}
			program, err := peer.Path.AtLeast(listen.Program.Path)
			if err != nil {
				return
			}
			reply, err := (&wire.ApplicationsDispatcher{Handler: applicationsReceiver{application: a.visible[Program(program)]}}).ExchangeFrameContext(listen.CallContext(call), call.Frame)
			if err == nil {
				_ = call.Reply(reply)
			}
		}()
	}
}

type applicationsReceiver struct{ application string }

func (applicationsReceiver) Register(wire.ApplicationDescriptor) (wire.ApplicationChange, error) {
	return wire.ApplicationChange{Outcome: wire.ApplicationOutcomeForbidden}, nil
}
func (applicationsReceiver) Remove(string) (wire.ApplicationChange, error) {
	return wire.ApplicationChange{Outcome: wire.ApplicationOutcomeForbidden}, nil
}
func (applicationsReceiver) Announce(wire.ApplicationPresence) (wire.ApplicationChange, error) {
	return wire.ApplicationChange{Outcome: wire.ApplicationOutcomeForbidden}, nil
}
func (applicationsReceiver) Withdraw(string, string) (wire.ApplicationChange, error) {
	return wire.ApplicationChange{Outcome: wire.ApplicationOutcomeForbidden}, nil
}
func (r applicationsReceiver) Observe(string, int64) (wire.ApplicationPage, error) {
	page := wire.ApplicationPage{Outcome: wire.ApplicationOutcomePage}
	if r.application != "" {
		page.Applications = []wire.ApplicationEntry{{
			Descriptor: wire.ApplicationDescriptor{Name: r.application, Title: "Visible " + r.application, Program: `C:\not-exposed\application.exe`},
			Scope:      wire.ScopeLocal,
			Instances:  []wire.ApplicationInstance{{Instance: "instance-" + r.application, ExpiresUnixMs: time.Now().Add(time.Minute).UnixMilli(), Contexts: []wire.ApplicationContext{{Name: "context-" + r.application, Revision: "r1"}}}},
		}}
	}
	return page, nil
}
func (applicationsReceiver) Activate(string) (wire.ApplicationActivationResult, error) {
	return wire.ApplicationActivationResult{Outcome: wire.ApplicationActivationOutcomeForbidden}, nil
}
func (applicationsReceiver) AskConfirmation(string) (wire.ApplicationChange, error) {
	return wire.ApplicationChange{Outcome: wire.ApplicationOutcomeForbidden}, nil
}
func (applicationsReceiver) ListStarts(string, int64) (wire.ApplicationStartPage, error) {
	return wire.ApplicationStartPage{Outcome: wire.ApplicationOutcomeForbidden, Starts: []wire.ApplicationStart{}}, nil
}

// untilTest is the bound a call takes when the test binary runs
// without a deadline (go test -timeout=0).
const untilTest = 10 * time.Minute

// TestContext bounds a call twice: it ends when the invoking test
// ends (it derives from t.Context()), and a twentieth of the test's remaining
// deadline early, so the test still reports which call it was waiting on
// before the test binary's own timeout.
func TestContext(t testing.TB) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(t.Context(), testBound(t))
}

// testBound is the time left for a call under the invoking test's
// deadline. Host load decides how long a process start takes; the test's
// caller decides how long the test may run.
func testBound(t testing.TB) time.Duration {
	t.Helper()
	if d, ok := t.(interface{ Deadline() (time.Time, bool) }); ok {
		if end, ok := d.Deadline(); ok {
			return time.Until(end) * 19 / 20
		}
	}
	return untilTest
}
