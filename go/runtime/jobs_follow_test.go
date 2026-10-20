package runtime

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"
	watch "github.com/openabstractions/abstraction-watch/go"
)

func TestRuntimeJobFollowsLeaveSubmitAndControlCapacity(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("Program proof refusal remains covered at connection boundary")
	}
	options := jobOptions(t)
	entered := make(chan struct{}, 64)
	options.JobMethodPolicy = func(ctx context.Context, _ *identity.Peer, service, method string) error {
		if service == "abstraction.job/operations@1" && method == "FollowWork" {
			entered <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	h, _ := runJobRuntime(t, options)
	if cap(h.jobs.slots) != 64 || cap(h.jobs.followSlots) != watch.DefaultWaiters {
		t.Fatal("job handler/follow bounds changed")
	}
	transport := listen.FrameClient{Endpoint: options.JobEndpoint, Server: fixtureServer(options.JobEndpoint), Timeout: 2 * time.Second, MaxFrame: acceptanceprovider.MaxFrameBytes}
	client := api.NewRecoverableAcceptanceClient(transport)
	window, err := client.GetHistoryWindow()
	if err != nil {
		t.Fatal(err)
	}
	original := api.Submission{Identity: api.RequestIdentity{Key: "before-follows", HistoryEpoch: window.HistoryEpoch}, Kind: "download", Spec: []byte(`{}`)}
	if result, err := client.Submit(original); err != nil || result.Outcome != api.AcceptanceOutcomeAccepted {
		t.Fatal(result, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	type answer struct {
		page api.WorkObservation
		err  error
	}
	done := make(chan answer, 64)
	finished, waiting := 0, 0
	defer func() {
		cancel()
		for finished < 64 {
			select {
			case <-done:
				finished++
			case <-time.After(3 * time.Second):
				t.Error("follow clients did not join")
				return
			}
		}
	}()
	for n := 0; n < 64; n++ {
		go func() {
			frames := listen.FrameClient{Endpoint: options.JobEndpoint, Server: fixtureServer(options.JobEndpoint), Timeout: 35 * time.Second, MaxFrame: acceptanceprovider.MaxFrameBytes}
			page, err := api.NewOperationControlClient(frames.WithContext(ctx)).FollowWork(original.Identity, "", 30000)
			done <- answer{page, err}
		}()
	}
	var refused []answer
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for waiting+finished < 64 {
		select {
		case <-entered:
			waiting++
		case answer := <-done:
			finished++
			refused = append(refused, answer)
		case <-deadline.C:
			t.Fatal("validated follows did not reach bounded policy admission")
		}
	}
	// The old shared-slot path reaches this point with all 64 policies held.
	during := original
	during.Identity.Key = "during-follows"
	if result, err := client.Submit(during); err != nil || result.Outcome != api.AcceptanceOutcomeAccepted {
		t.Fatalf("Submit starved by held follows: %+v %v (waiting=%d refused=%d)", result, err, waiting, finished)
	}
	if result, err := client.CancelWork(during.Identity); err != nil || result.Outcome != api.CancellationOutcomeRequested {
		t.Fatal("control starved by held follows", result, err)
	}
	if waiting != watch.DefaultWaiters || finished != 64-watch.DefaultWaiters {
		t.Fatalf("follow bound waiting=%d refused=%d", waiting, finished)
	}
	for _, answer := range refused {
		if answer.err != nil || answer.page.Outcome != api.WorkObservationOutcomeUnavailable || answer.page.Snapshot != nil || answer.page.Next != "" {
			t.Fatal("excess follow did not refuse without a work read", answer)
		}
	}
	cancel()
	for finished < 64 {
		select {
		case answer := <-done:
			finished++
			if !errors.Is(answer.err, context.Canceled) {
				t.Fatal("cancelled follow", answer)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("cancelled follow did not join")
		}
	}
	if result, err := api.NewOperationControlClient(transport).ObserveWork(original.Identity); err != nil || result.Snapshot == nil || result.Snapshot.CancellationRequested {
		t.Fatal("ending follows changed accepted work", result, err)
	}
	awaitJobFollowRelease(t, h.jobs)
}

func awaitJobFollowRelease(t *testing.T, host *jobHost) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for len(host.followSlots) != 0 || len(host.slots) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("job slots leaked: follows=%d total=%d", len(host.followSlots), len(host.slots))
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRuntimeJobFollowCapacityReturnsAfterPolicyAndCancellation(t *testing.T) {
	if programProofUnavailable() {
		t.Skip("Program proof refusal remains covered at connection boundary")
	}
	for _, action := range []string{"denied", "unavailable", "cancel"} {
		t.Run(action, func(t *testing.T) {
			options := jobOptions(t)
			var hold atomic.Bool
			hold.Store(true)
			entered, unblock := make(chan struct{}, 1), make(chan struct{})
			options.JobMethodPolicy = func(ctx context.Context, _ *identity.Peer, service, method string) error {
				if service == "abstraction.job/operations@1" && method == "FollowWork" && hold.Load() {
					entered <- struct{}{}
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-unblock:
						if action == "unavailable" {
							return acceptanceprovider.ErrPolicyUnavailable
						}
						return errors.New("policy denied")
					}
				}
				return nil
			}
			h, _ := runJobRuntime(t, options)
			transport := listen.FrameClient{Endpoint: options.JobEndpoint, Server: fixtureServer(options.JobEndpoint), Timeout: 2 * time.Second, MaxFrame: acceptanceprovider.MaxFrameBytes}
			client := api.NewRecoverableAcceptanceClient(transport)
			window, err := client.GetHistoryWindow()
			if err != nil {
				t.Fatal(err)
			}
			submission := api.Submission{Identity: api.RequestIdentity{Key: "capacity-return", HistoryEpoch: window.HistoryEpoch}, Kind: "download", Spec: []byte(`{}`)}
			if result, err := client.Submit(submission); err != nil || result.Outcome != api.AcceptanceOutcomeAccepted {
				t.Fatal(result, err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			type answer struct {
				page api.WorkObservation
				err  error
			}
			done := make(chan answer, 1)
			go func() {
				page, err := api.NewOperationControlClient(transport.WithContext(ctx)).FollowWork(submission.Identity, "", 30000)
				done <- answer{page, err}
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("follow policy did not enter")
			}
			if len(h.jobs.followSlots) != 1 {
				t.Fatal("follow was not class-admitted before policy")
			}
			if action == "cancel" {
				cancel()
			} else {
				close(unblock)
			}
			select {
			case result := <-done:
				if action == "cancel" {
					if !errors.Is(result.err, context.Canceled) {
						t.Fatal(result)
					}
				} else {
					want := api.WorkObservationOutcomeForbidden
					if action == "unavailable" {
						want = api.WorkObservationOutcomeUnavailable
					}
					if result.err != nil || result.page.Outcome != want || result.page.Snapshot != nil || result.page.Next != "" {
						t.Fatal(result)
					}
				}
			case <-time.After(3 * time.Second):
				t.Fatal("follow did not finish")
			}
			awaitJobFollowRelease(t, h.jobs)
			hold.Store(false)
			if result, err := api.NewOperationControlClient(transport).FollowWork(submission.Identity, "", 0); err != nil || result.Outcome != api.WorkObservationOutcomeChanged || result.Snapshot == nil {
				t.Fatal("released follow capacity not reusable", result, err)
			}
			awaitJobFollowRelease(t, h.jobs)
		})
	}
}

func TestJobConnectionBudgetKeepsOrdinaryAndBoundsFollow(t *testing.T) {
	var observed context.Context
	ctx, policy, close := jobConnectionBudget(t.Context(), func(ctx context.Context, _ *identity.Peer, _, _ string) error { observed = ctx; return nil })
	defer close()
	if err := policy(ctx, nil, "abstraction.job/operations@1", "ObserveWork"); err != nil {
		t.Fatal(err)
	}
	deadline, ok := observed.Deadline()
	if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 5*time.Second {
		t.Fatal("ordinary budget changed", deadline)
	}
	if err := policy(ctx, nil, "abstraction.job/operations@1", "FollowWork"); err != nil {
		t.Fatal(err)
	}
	deadline, ok = observed.Deadline()
	if !ok || time.Until(deadline) <= 30*time.Second || time.Until(deadline) > 35*time.Second {
		t.Fatal("follow budget unbounded", deadline)
	}
	if err := policy(ctx, nil, "abstraction.job/operations@1", "FollowWork"); err != nil {
		t.Fatal("recheck revived guard", err)
	}
	if err := policy(ctx, nil, "abstraction.job/operations@1", "ReadResult"); err != nil {
		t.Fatal(err)
	}
	deadline, _ = observed.Deadline()
	if time.Until(deadline) > 5*time.Second {
		t.Fatal("follow changed other methods", deadline)
	}
}

func TestJobConnectionBudgetCannotReviveExpiredGuardOrGrantOperator(t *testing.T) {
	parent, cancel := context.WithCancel(t.Context())
	cancel()
	ctx, policy, close := jobConnectionBudget(parent, nil)
	defer close()
	if err := policy(ctx, nil, "abstraction.job/operations@1", "FollowWork"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	live, plain, finish := jobConnectionBudget(t.Context(), nil)
	defer finish()
	if err := plain(live, nil, acceptanceprovider.OperatorService, "ListAccountWork"); err == nil {
		t.Fatal("budget adapter supplied operator authority")
	}
	if err := plain(live, nil, "abstraction.job/operations@1", "ObserveWork"); err != nil {
		t.Fatal("ordinary host authorization changed", err)
	}
}

func TestJobConnectionBudgetRetainsValidatedContextAndEarlierCancellation(t *testing.T) {
	type validatedKey struct{}
	calls := 0
	ctx, policy, close := jobConnectionBudget(t.Context(), func(ctx context.Context, _ *identity.Peer, _, _ string) error {
		calls++
		if ctx.Value(validatedKey{}) != "validated method" {
			t.Fatal("budget discarded validated method context")
		}
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > time.Second {
			t.Fatal("budget widened incoming deadline", deadline)
		}
		return nil
	})
	defer close()
	method, cancel := context.WithTimeout(context.WithValue(ctx, validatedKey{}, "validated method"), time.Second)
	defer cancel()
	if err := policy(method, nil, "abstraction.job/acceptance@1", "Submit"); err != nil || calls != 1 {
		t.Fatal("validated call refused", err, calls)
	}
	cancel()
	if err := policy(method, nil, "abstraction.job/acceptance@1", "Submit"); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal("cancelled call reached policy", err, calls)
	}
}
