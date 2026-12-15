//go:build windows || linux

package resolution

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	wire "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
)

// installedButStopped is default discovery with an installation selected and
// no runtime listening at its endpoint.
func installedButStopped(t *testing.T) (*Machine, bootstrap.Selection) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	principal, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	selected := bootstrap.Selection{Endpoint: unusedEndpoint(t, "activation"), Server: listen.ServerExpectation{Principal: identity.User{Kind: "windows", SID: principal.Uid}, Program: exe}}
	if runtime.GOOS == "linux" {
		selected.Server.Principal = identity.User{Kind: "posix", UID: os.Geteuid(), GID: -1}
	}
	machine := Discover()
	machine.selectInstalled = func(context.Context) (bootstrap.Selection, error) { return selected, nil }
	return machine, selected
}

// serveResolver answers one resolver exchange at endpoint, as an activated
// runtime would.
func serveResolver(t *testing.T, endpoint string) <-chan error {
	t.Helper()
	listener, err := listen.Listen(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		defer listener.Close()
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		call, err := listen.ReceiveFramed(ctx, conn, listen.Program, 1<<20)
		if err != nil {
			done <- err
			return
		}
		defer call.Close()
		dispatcher := wire.ResolverDispatcher{Handler: selectionResolver{}}
		reply, err := dispatcher.ExchangeFrame(call.Frame)
		if err == nil {
			err = call.Reply(reply)
		}
		done <- err
	}()
	return done
}

func TestDiscoveryActivatesAnInstalledButStoppedRuntimeOnce(t *testing.T) {
	machine, selected := installedButStopped(t)
	var activations atomic.Int32
	var served <-chan error
	machine.activate = func(ctx context.Context, selection bootstrap.Selection) error {
		activations.Add(1)
		if selection.Server.Program != selected.Server.Program {
			t.Errorf("activated %q, want the selected installation %q", selection.Server.Program, selected.Server.Program)
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("activation has no budget")
		}
		served = serveResolver(t, selected.Endpoint)
		return nil
	}
	if _, err := machine.ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{}); err != nil {
		t.Fatal(err)
	}
	if activations.Load() != 1 {
		t.Fatalf("activations %d", activations.Load())
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}

func TestPublicDiscoveryDemandStartKeepsOriginalCallerDeadline(t *testing.T) {
	machine, _ := installedButStopped(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	wantDeadline, _ := ctx.Deadline()
	calls := 0
	machine.activate = func(activation context.Context, _ bootstrap.Selection) error {
		calls++
		deadline, bounded := activation.Deadline()
		if !bounded || !deadline.Equal(wantDeadline) {
			t.Errorf("activation deadline %v, want original %v", deadline, wantDeadline)
		}
		<-activation.Done()
		return activation.Err()
	}
	_, err := machine.ResolveService(ctx, "abstraction.logging/sink@1", Requirements{})
	if !errors.Is(err, context.DeadlineExceeded) || calls != 1 {
		t.Fatalf("public resolution escaped original demand-start budget: calls=%d err=%v", calls, err)
	}
}

func TestDiscoveryReportsAnUpgradeInProgressAsItsOwnStatus(t *testing.T) {
	machine, _ := installedButStopped(t)
	refusal := fmt.Errorf("%w: start refused: an upgrade of this installation is in progress", bootstrap.ErrUpgradeInProgress)
	calls := 0
	machine.activate = func(context.Context, bootstrap.Selection) error { calls++; return refusal }
	_, err := machine.ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{})
	var refused *Error
	if !errors.As(err, &refused) || refused.Status != UpgradeInProgress || !errors.Is(err, bootstrap.ErrUpgradeInProgress) || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	if _, ok := refused.Refusal(); ok {
		t.Fatal("upgrade_in_progress reported as a resolver refusal")
	}
}

func TestDiscoveryReportsARefusedActivationAsRuntimeUnavailable(t *testing.T) {
	machine, _ := installedButStopped(t)
	calls := 0
	machine.activate = func(context.Context, bootstrap.Selection) error {
		calls++
		return fmt.Errorf("%w: the caller's token is elevated", bootstrap.ErrActivationRefused)
	}
	_, err := machine.ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{})
	resolutionError(t, err, RuntimeUnavailable, "the installed runtime at "+machineEndpoint(t, machine))
	if !errors.Is(err, bootstrap.ErrActivationRefused) || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func machineEndpoint(t *testing.T, m *Machine) string {
	selected, err := m.selectInstalled(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return selected.Endpoint
}

// Nothing installed is runtime_unavailable, and nothing is started.
func TestDiscoveryWithNoInstallationActivatesNothing(t *testing.T) {
	machine := Discover()
	machine.selectInstalled = func(context.Context) (bootstrap.Selection, error) {
		return bootstrap.Selection{}, bootstrap.ErrNoTrustedInstallation
	}
	machine.activate = func(context.Context, bootstrap.Selection) error {
		t.Fatal("activated with no installation")
		return nil
	}
	_, err := machine.ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{})
	resolutionError(t, err, RuntimeUnavailable, "the installed runtime")
	if !errors.Is(err, bootstrap.ErrNoTrustedInstallation) {
		t.Fatal(err)
	}
}

// Explicit endpoints are the caller's choice; an absent one is reported as is.
func TestExplicitEndpointsAreNeverActivated(t *testing.T) {
	_, selected := installedButStopped(t)
	for name, machine := range map[string]*Machine{
		"verified":   NewVerified(selected.Endpoint, selected.Server),
		"unverified": NewUnverified(selected.Endpoint),
	} {
		machine.activate = func(context.Context, bootstrap.Selection) error { t.Fatalf("%s endpoint activated", name); return nil }
		_, err := machine.ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{})
		resolutionError(t, err, RuntimeUnavailable, "the explicit endpoint "+selected.Endpoint)
	}
}

// This checks the production platform gate with no injected activation success.
// The backend's OS operations have separate actual-body inert fixtures.
func TestDefaultActivationGateRequiresAbsentInstalledEndpoint(t *testing.T) {
	machine, selected := installedButStopped(t)
	if machine.activate != nil {
		t.Fatal("fixture bypasses production activation gate")
	}
	ctx := context.Background()
	if !machine.activates(ctx, &selected.Server, false, os.ErrNotExist) {
		t.Fatal("supported platform refused default absent endpoint")
	}
	for _, err := range []error{os.ErrPermission, listen.ErrServerUntrusted, errors.Join(os.ErrNotExist, listen.ErrServerUntrusted), context.DeadlineExceeded} {
		if machine.activates(ctx, &selected.Server, false, err) {
			t.Fatalf("non-absence activated: %v", err)
		}
	}
	if machine.activates(ctx, &selected.Server, true, os.ErrNotExist) || machine.activates(ctx, nil, false, os.ErrNotExist) {
		t.Fatal("explicit environment or missing installation activated")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if machine.activates(cancelled, &selected.Server, false, os.ErrNotExist) {
		t.Fatal("cancelled caller activated")
	}
	development := NewVerified(selected.Endpoint, selected.Server)
	if development.activates(ctx, &selected.Server, false, os.ErrNotExist) {
		t.Fatal("explicit development selection activated")
	}
}

func TestActivationBudgetLivesThroughRetryAndCombinedCancel(t *testing.T) {
	machine, selected := installedButStopped(t)
	var activationContext context.Context
	var served <-chan error
	machine.activate = func(ctx context.Context, _ bootstrap.Selection) error {
		activationContext = ctx
		served = serveResolver(t, selected.Endpoint)
		return nil
	}
	resolver, server, explicit, lookedFor, err := machine.resolverSelection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	request := wire.ResolveRequest{Capability: "abstraction.logging", Contracts: []string{"abstraction.logging/sink@1"}, Scope: wire.ScopeAny}
	_, retry, cancel, err := machine.resolveActivating(context.Background(), context.Background(), resolver, server, explicit, request, request.Capability, request.Contracts[0], lookedFor)
	defer cancel()
	if err != nil {
		t.Fatal(err)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	activationEnd, ok := activationContext.Deadline()
	if !ok {
		t.Fatal("activation has no deadline")
	}
	retryEnd, ok := retry.Deadline()
	if !ok || retryEnd.After(activationEnd) {
		t.Fatal("retry escaped the activation budget")
	}
	if activationContext.Err() != nil || retry.Err() != nil {
		t.Fatal("budget was cancelled before retry completion was received")
	}
	cancel()
	if !errors.Is(activationContext.Err(), context.Canceled) || !errors.Is(retry.Err(), context.Canceled) {
		t.Fatal("combined cancel did not release both contexts")
	}
}

func TestActivationFailureReleasesDefaultBudget(t *testing.T) {
	for _, stage := range []string{"activation", "retry"} {
		machine, _ := installedButStopped(t)
		var activationContext context.Context
		machine.activate = func(ctx context.Context, _ bootstrap.Selection) error {
			activationContext = ctx
			if stage == "activation" {
				return bootstrap.ErrUpgradeInProgress
			}
			return nil
		}
		resolver, server, explicit, lookedFor, err := machine.resolverSelection(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		request := wire.ResolveRequest{Capability: "abstraction.logging", Contracts: []string{"abstraction.logging/sink@1"}, Scope: wire.ScopeAny}
		_, retry, cancel, err := machine.resolveActivating(context.Background(), context.Background(), resolver, server, explicit, request, request.Capability, request.Contracts[0], lookedFor)
		defer cancel()
		if err == nil || !errors.Is(activationContext.Err(), context.Canceled) {
			t.Fatalf("%s left activation budget alive: %v", stage, err)
		}
		if stage == "retry" && !errors.Is(retry.Err(), context.Canceled) {
			t.Fatal("failed retry context was not released")
		}
	}
}

// A failed start is remembered for every resolver of the Machine and its
// copies: within the retry wait they report it without starting again, and
// after it one start runs and its failure doubles the wait. A start that ends
// with the caller's budget is the caller's timeout and is not remembered.
func TestAFailedStartIsRememberedByEveryResolverOfTheMachine(t *testing.T) {
	previous, previousMax := activationRetry, activationRetryMax
	activationRetry, activationRetryMax = 200*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { activationRetry, activationRetryMax = previous, previousMax })
	machine, _ := installedButStopped(t)
	var calls atomic.Int32
	machine.activate = func(context.Context, bootstrap.Selection) error {
		calls.Add(1)
		return fmt.Errorf("%w: the runtime exited at start", bootstrap.ErrActivationRefused)
	}
	resolveAll := func() {
		t.Helper()
		if _, err := machine.ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{}); !errors.Is(err, bootstrap.ErrActivationRefused) {
			t.Fatalf("sink: %v", err)
		}
		if _, err := machine.WithProviderTrust(nil).ResolveService(context.Background(), "abstraction.logging/crash@1", Requirements{}); !errors.Is(err, bootstrap.ErrActivationRefused) {
			t.Fatalf("crash through a copy: %v", err)
		}
	}
	resolveAll()
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d starts within the retry wait, want 1", n)
	}
	time.Sleep(250 * time.Millisecond)
	resolveAll()
	if n := calls.Load(); n != 2 {
		t.Fatalf("%d starts after the retry wait, want 2", n)
	}
	// The second failure doubled the wait to its bound of 300 ms.
	time.Sleep(250 * time.Millisecond)
	resolveAll()
	if n := calls.Load(); n != 2 {
		t.Fatalf("%d starts within the doubled wait, want 2", n)
	}

	timedOut, _ := installedButStopped(t)
	var timeouts atomic.Int32
	timedOut.activate = func(ctx context.Context, _ bootstrap.Selection) error {
		timeouts.Add(1)
		<-ctx.Done()
		return ctx.Err()
	}
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		_, err := timedOut.ResolveService(ctx, "abstraction.logging/sink@1", Requirements{})
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	}
	if n := timeouts.Load(); n != 2 {
		t.Fatalf("%d starts, want each caller's timed-out start run and none remembered", n)
	}
}
