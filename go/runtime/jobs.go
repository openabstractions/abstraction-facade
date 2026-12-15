package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"github.com/openabstractions/abstraction-facade/go/resolution"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
	jobapi "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"
	watch "github.com/openabstractions/abstraction-watch/go"
)

// JobDrainBound is how long a stopping runtime gives its accepted jobs to
// reach a checkpoint and give their leases back (serve CONTRACT.md RUN-U3).
const JobDrainBound = 3 * time.Second

// jobHost composes admission and optional execution with the shared transport.
// The semaphore bounds active connections, including incomplete frames. Accepted
// store mutations finish under provider ownership when callers stop waiting.
type jobHost struct {
	listener listen.Listener
	provider *acceptanceprovider.Provider
	// root is the provider's store root, whose change events postEndedOperations follows.
	root         string
	owner        string
	policy       func(*identity.Peer) bool
	methodPolicy acceptanceprovider.MethodPolicy
	// unhook removes the rights change subscription standing added.
	unhook      func()
	ctx         context.Context
	cancel      context.CancelFunc
	closeOnce   sync.Once
	lifecycle   sync.Mutex
	serving     bool
	closed      bool
	rootLease   io.Closer
	releaseOnce sync.Once
	// workers holds the admission connection workers; executor holds the
	// executor goroutine. Only the executor wait is bounded (RUN-U3).
	workers  sync.WaitGroup
	executor sync.WaitGroup
	slots    listen.CallAdmission
	// followSlots bounds validated follows before method policy can wait.
	// The shared slots still bound all handlers through their return.
	followSlots chan struct{}
	onError     func(error)
	onStopped   func()
	execution   bool
}

// collectTmp retains the existing host/root lifetime through an explicit pass.
// Close cannot release the root to a successor while removal is in progress.
func (h *jobHost) collectTmp(ctx context.Context, now time.Time, maxRetention time.Duration) ([]acceptanceprovider.TmpRemoval, error) {
	h.lifecycle.Lock()
	defer h.lifecycle.Unlock()
	if h.closed {
		return nil, errors.New("runtime jobs: collection host is closed")
	}
	return h.provider.CollectTmp(ctx, now, maxRetention)
}

// collectPartials holds the host/root lifetime through a partial-only pass,
// as collectTmp does.
func (h *jobHost) collectPartials(ctx context.Context, now time.Time, minAge time.Duration) ([]acceptanceprovider.TmpRemoval, error) {
	h.lifecycle.Lock()
	defer h.lifecycle.Unlock()
	if h.closed {
		return nil, errors.New("runtime jobs: collection host is closed")
	}
	return h.provider.CollectEndedPartials(ctx, now, minAge)
}

// discardPartial holds the host/root lifetime through the person's discard of
// one ended failed or cancelled operation's partial file.
func (h *jobHost) discardPartial(ctx context.Context, operationID string) ([]acceptanceprovider.TmpRemoval, error) {
	h.lifecycle.Lock()
	defer h.lifecycle.Unlock()
	if h.closed {
		return nil, errors.New("runtime jobs: collection host is closed")
	}
	return h.provider.DiscardEndedPartial(ctx, operationID)
}

// jobRootWait is how long a starting runtime waits for a predecessor that
// still drains the same store: the drain bound and the time its last leases
// take to lapse and its root to close.
const jobRootWait = JobDrainBound + 2*time.Second

// followMethod names the job long-polls, FollowWork, FollowJob and the
// inventory observes (JOB-N2, JOB-N3, JOB-N4), which wait up to 30 s past the
// ordinary call budget.
func followMethod(service, method string) bool {
	return acceptanceprovider.LongPollMethod(service, method)
}

// jobConnectionBudget retains the ordinary framing/method budget. Only the
// generated dispatcher's validated FollowWork or FollowJob call can release
// that guard.
func jobConnectionBudget(parent context.Context, policy acceptanceprovider.MethodPolicy) (context.Context, acceptanceprovider.MethodPolicy, func()) {
	call, cancel := context.WithTimeout(parent, 35*time.Second)
	ordinary, finishOrdinary := context.WithTimeout(call, 5*time.Second)
	stopOrdinary := context.AfterFunc(ordinary, cancel)
	deadline, _ := ordinary.Deadline()
	following := false
	bounded := func(ctx context.Context, peer *identity.Peer, service, method string) error {
		if followMethod(service, method) {
			if !following {
				if ordinary.Err() != nil || !time.Now().Before(deadline) || !stopOrdinary() {
					cancel()
					return context.DeadlineExceeded
				}
				following = true
			}
		} else {
			// Keep the validated method context, including SubmitKind, while
			// retaining the ordinary connection's fixed deadline.
			bounded, finish := context.WithDeadline(ctx, deadline)
			defer finish()
			ctx = bounded
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if policy != nil {
			return policy(ctx, peer, service, method)
		}
		// A budget adapter is not an operator policy. Preserve JOB-A13's
		// refusal when no account-wide decision was configured by the host.
		if service == acceptanceprovider.OperatorService {
			return errors.New("runtime jobs: operator policy required")
		}
		return nil
	}
	return call, bounded, func() { stopOrdinary(); finishOrdinary(); cancel() }
}

// listenJobsAfterDrain is listenJobs for a runtime that may replace one still
// draining its store (RUN-U3): another host's root is asked again until
// jobRootWait passes. Any other failure returns at once.
func listenJobsAfterDrain(endpoint, root, logicalOwner, osOwner string, policy func(*identity.Peer) bool, executor acceptanceprovider.Executor, managed bool, open ...acceptanceprovider.Options) (*jobHost, error) {
	deadline := time.Now().Add(jobRootWait)
	for {
		h, err := listenJobs(endpoint, root, logicalOwner, osOwner, policy, executor, managed, open...)
		if !errors.Is(err, acceptanceprovider.ErrHostActive) || !time.Now().Before(deadline) {
			return h, err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func listenJobs(endpoint, root, logicalOwner, osOwner string, policy func(*identity.Peer) bool, executor acceptanceprovider.Executor, managed bool, open ...acceptanceprovider.Options) (*jobHost, error) {
	lease, err := acceptanceprovider.AcquireHost(root)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			lease.Close()
		}
	}()
	var p *acceptanceprovider.Provider
	if managed {
		p, err = acceptanceprovider.OpenManaged(root, executor, open...)
	} else {
		p, err = acceptanceprovider.OpenWithExecutor(root, logicalOwner, executor, open...)
	}
	if err != nil {
		return nil, err
	}
	if err = p.EnableCanonicalSubjects(); err != nil {
		return nil, err
	}
	l, err := listen.ListenFramed(endpoint, listen.Program)
	if err != nil {
		return nil, err
	}
	keep = true
	ctx, cancel := context.WithCancel(context.Background())
	return &jobHost{root: root, rootLease: lease, listener: listen.Sessions(l, listen.SessionOptions{MaxSessions: 64}), provider: p, owner: osOwner, policy: policy, ctx: ctx, cancel: cancel, slots: listen.NewCallAdmission(64), followSlots: make(chan struct{}, watch.DefaultWaiters), execution: executor != nil}, nil
}

// standing has the provider decide accepted work again while it runs, and
// recheck every unfinished job on each committed rights change
// (abstraction-job JOB-A18). Called once, before serving.
func (h *jobHost) standing(decide acceptanceprovider.StandingDecider, changes func(func()) func()) {
	if decide == nil {
		return
	}
	h.provider.SetStanding(decide)
	if changes != nil {
		provider, ctx := h.provider, h.ctx
		h.unhook = changes(func() { provider.RecheckSoon(ctx) })
	}
}

func (h *jobHost) candidate(endpoint string) resolution.Candidate {
	return resolution.Candidate{Ready: true, Reference: wire.ServiceReference{
		Provider: h.provider.LogicalOwner(), Capability: "abstraction.job", Contract: "abstraction.job/acceptance@1",
		Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: endpoint,
		Guarantees: h.provider.SupportedGuarantees(),
	}}
}

func (h *jobHost) authorize(peer *identity.Peer) (string, error) {
	if peer == nil {
		return "", errors.New("runtime jobs: caller evidence required")
	}
	subject, verdict := identity.AdmitOwner(peer, identity.Need{User: listen.Program.User}, h.owner)
	if verdict == identity.OwnerOtherAccount {
		return "", errors.New("runtime jobs: caller belongs to another owner")
	}
	if verdict != identity.OwnerAdmitted {
		return "", errors.New("runtime jobs: caller identity required")
	}
	// A process inside an OA box owns its box's jobs, never its image's
	// (ID-O1): two boxes of one app never see each other's jobs.
	path, err := identity.ScopeProgram(peer, listen.Program.Path)
	if err != nil || path == "" {
		return "", errors.New("runtime jobs: proven absolute program path required")
	}
	if h.policy != nil && !h.policy(peer) {
		return "", errors.New("runtime jobs: program refused by policy")
	}
	return OwnerProgramScope(subject.AccountKind, subject.Account, path)
}

func (h *jobHost) authorizeBinding(peer *identity.Peer) (acceptanceprovider.Binding, error) {
	scope, err := h.authorize(peer)
	if err != nil {
		return acceptanceprovider.Binding{}, err
	}
	subject, verdict := identity.AdmitOwner(peer, identity.Need{User: listen.Program.User, Path: listen.Program.Path}, h.owner)
	if verdict != identity.OwnerAdmitted {
		return acceptanceprovider.Binding{}, errors.New("runtime jobs: caller identity required")
	}
	path, err := identity.ScopeProgram(peer, listen.Program.Path)
	if err != nil {
		return acceptanceprovider.Binding{}, err
	}
	return acceptanceprovider.Binding{Scope: scope, Origin: "local", Subject: &acceptanceprovider.AuthenticatedSubject{
		AccountKind: subject.AccountKind, Account: subject.Account, Executable: identity.CleanScopeProgram(path), Program: subject.Program,
	}}, nil
}

func unavailableOfferDownload() jobapi.SetAcceptance {
	return jobapi.SetAcceptance{Outcome: jobapi.AcceptanceOutcomeUnavailable, Receipts: []jobapi.Receipt{}, Reason: "job service unavailable"}
}

func (h *jobHost) offerDownload(ctx context.Context, call *listen.FramedCall, key string, files []jobapi.Submission) jobapi.SetAcceptance {
	h.lifecycle.Lock()
	if h.closed || !h.serving || h.provider == nil || h.methodPolicy == nil {
		h.lifecycle.Unlock()
		return unavailableOfferDownload()
	}
	// This shares the Job connection limit without closing the outer Panel
	// exchange on a busy Job host. The request gets a typed unavailable result.
	select {
	case h.slots <- struct{}{}:
	default:
		h.lifecycle.Unlock()
		return unavailableOfferDownload()
	}
	h.workers.Add(1)
	h.lifecycle.Unlock()
	defer h.workers.Done()
	defer func() { <-h.slots }()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	request, policy, finish := jobConnectionBudget(ctx, h.methodPolicy)
	defer finish()
	return h.provider.OfferDownload(request, call, h.authorizeBinding, policy, key, files)
}

// OwnerProgramScope is the caller scope the job host binds for an authenticated
// account and program. Operators use it to state legacy ownership mappings for
// acceptanceprovider.MigrateLegacy; it confers no authority by itself.
// Versioned and length-delimited by JSON; neither PID nor request claims enter
// this namespace. This is observed executable-path identity, not code signing
// identity. Moving the executable changes its scope; restarting it does not.
func OwnerProgramScope(userKind, principal, programPath string) (string, error) {
	return acceptanceprovider.LocalSubjectScope(userKind, principal, programPath)
}

func (h *jobHost) Close() error {
	var err error
	h.closeOnce.Do(func() {
		h.lifecycle.Lock()
		h.closed = true
		serving := h.serving
		h.lifecycle.Unlock()
		if !serving {
			defer h.releaseRoot()
		}
		if h.unhook != nil {
			h.unhook()
		}
		h.cancel()
		// A recheck pass the rights change hook started returns before the
		// root is released, and writes nothing after Close (JOB-A18).
		h.provider.StopRechecks()
		err = h.listener.Close()
		// Remove readiness before any in-flight provider calls are drained.
		if h.onStopped != nil {
			h.onStopped()
		}
	})
	return err
}

// errJobDrainLapsed reports a drain its bound ended while the executor still
// ran.
var errJobDrainLapsed = errors.New("executor still running")

// drain runs after Close: the listener is closed, the context is cancelled and
// permit refuses new calls. An executing host asks for every lease back by
// JobDrainBound and waits that long for its executor to reach a checkpoint and
// let go. Whatever the executor still holds then lapses, and the successor
// acquires it at the next epoch (RUN-U3, abstraction-job JOB-R9). An executor
// step that ignores the stop keeps running until the process ends; the store
// refuses each of its record writes at the old epoch. Admitted calls hold no
// lease and no epoch fences them, so drain then waits for every connection
// worker without a bound before the root goes to the successor. They end
// promptly: dispatch is synchronous and the cancelled context ends each
// connection after its current call.
func (h *jobHost) drain() {
	defer h.workers.Wait()
	if !h.execution {
		return
	}
	h.yield(JobDrainBound)
	drained := make(chan struct{})
	go func() {
		h.executor.Wait()
		close(drained)
	}()
	bound := time.NewTimer(JobDrainBound)
	defer bound.Stop()
	select {
	case <-drained:
	case <-bound.C:
		if h.onError != nil {
			h.onError(fmt.Errorf("runtime jobs: %w after the %s drain; its leases lapse now", errJobDrainLapsed, JobDrainBound))
		}
	}
	h.yield(0)
}

func (h *jobHost) yield(grace time.Duration) {
	if err := h.provider.YieldHeld(grace); err != nil && h.onError != nil {
		h.onError(fmt.Errorf("runtime jobs: drain: %w", err))
	}
}

func (h *jobHost) releaseRoot() {
	h.releaseOnce.Do(func() {
		if h.provider != nil {
			if err := h.provider.CloseInventory(); err != nil && h.onError != nil {
				h.onError(err)
			}
		}
		if h.rootLease != nil {
			h.rootLease.Close()
		}
	})
}

func (h *jobHost) Serve(ctx context.Context) error {
	h.lifecycle.Lock()
	if h.closed {
		h.lifecycle.Unlock()
		return nil
	}
	if h.serving {
		h.lifecycle.Unlock()
		return errors.New("runtime jobs: host already served")
	}
	h.serving = true
	h.lifecycle.Unlock()
	defer h.releaseRoot()
	stop := context.AfterFunc(ctx, func() { h.Close() })
	defer stop()
	defer h.drain()
	defer h.Close()
	if h.execution {
		h.executor.Add(1)
		go func() {
			defer h.executor.Done()
			err := h.provider.Execute(h.ctx)
			if h.ctx.Err() == nil {
				if err == nil {
					err = errors.New("runtime jobs: executor stopped")
				}
				if h.onError != nil {
					h.onError(err)
				}
				h.Close()
			}
		}()
	}
	for {
		conn, err := h.listener.Accept()
		if err != nil {
			if h.ctx.Err() != nil || ctx.Err() != nil {
				return nil
			}
			return err
		}
		release, admitted := h.slots.Take(conn)
		if !admitted {
			if h.onError != nil {
				h.onError(errors.New("runtime jobs: concurrent connection limit reached"))
			}
			continue
		}
		h.workers.Add(1)
		go func() {
			defer h.workers.Done()
			following := false
			defer func() {
				if following {
					<-h.followSlots
				}
			}()
			defer release()
			defer conn.Close()
			request, policy, cancel := jobConnectionBudget(h.ctx, h.methodPolicy)
			defer cancel()
			boundedPolicy := func(ctx context.Context, peer *identity.Peer, service, method string) error {
				if followMethod(service, method) && !following {
					select {
					case h.followSlots <- struct{}{}:
						following = true
					default:
						return acceptanceprovider.ErrPolicyUnavailable
					}
				}
				return policy(ctx, peer, service, method)
			}
			err := acceptanceprovider.HandleConnectionWithBindingPolicy(request, conn, h.provider, h.authorizeBinding, boundedPolicy)
			if err != nil && h.onError != nil && h.ctx.Err() == nil {
				h.onError(err)
			}
		}()
	}
}
