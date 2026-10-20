package client

import (
	"context"
	"errors"
	"io/fs"
	"runtime"
	"sync"
	"time"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"github.com/openabstractions/abstraction-identity/listen"
)

// UpgradeInProgress is a resolution that found the installed runtime stopped
// while an installer replaces it; see resolution.UpgradeInProgress.
const UpgradeInProgress = resolution.UpgradeInProgress

// resolveActivating is the resolver call of default discovery. On Windows/Linux,
// when an installation was selected and its resolver endpoint does not exist,
// it runs that installation's `openabstractions start` once within the
// caller's budget and asks again. After a failed start, the Machine's
// resolvers report that failure without starting again until its retry time. An explicit endpoint (including one named by
// ABSTRACTION_RUNTIME_ENDPOINT), a missing installation, a refused connection
// and an untrusted server are reported as they are. The returned context
// bounds the rest of the resolution.
func (m *Machine) resolveActivating(caller, ctx context.Context, resolver *resolution.Client, server *listen.ServerExpectation, environmentEndpoint bool,
	request wire.ResolveRequest, capability, contract, lookedFor string) (wire.ResolveResult, context.Context, context.CancelFunc, error) {
	result, err := resolver.Resolve(ctx, request)
	if err == nil || !m.activates(caller, server, environmentEndpoint, err) {
		return result, ctx, func() {}, err
	}
	activate := m.activate
	if activate == nil {
		activate = bootstrap.ActivateInstalled
	}
	budget, cancelBudget := caller, context.CancelFunc(func() {})
	if _, ok := caller.Deadline(); !ok {
		budget, cancelBudget = context.WithTimeout(caller, bootstrap.DefaultActivationBudget)
	}
	activation := m.start(budget, activate, bootstrap.Selection{Server: *server})
	if errors.Is(activation, bootstrap.ErrUpgradeInProgress) {
		cancelBudget()
		return wire.ResolveResult{}, ctx, func() {}, &ResolutionError{Status: UpgradeInProgress, Capability: capability, Contract: contract, LookedFor: lookedFor, Err: activation}
	}
	if activation != nil {
		cancelBudget()
		return wire.ResolveResult{}, ctx, func() {}, errors.Join(err, activation)
	}
	// The retry consumes what remains of the activation budget, including when
	// the caller supplied no deadline. Keep both owners alive until completion.
	retry, cancelRetry := context.WithTimeout(budget, 2*time.Second)
	cancel := func() { cancelRetry(); cancelBudget() }
	result, err = resolver.Resolve(retry, request)
	if err != nil {
		cancel()
	}
	return result, retry, cancel, err
}

// activates reports an absent resolver endpoint of a selected installation, on
// the platform whose SDK starts the installed runtime. An endpoint named by
// ABSTRACTION_RUNTIME_ENDPOINT is the client's explicit choice, like m.server
// and m.unverified: its absence is reported at once, never activated.
func (m *Machine) activates(caller context.Context, server *listen.ServerExpectation, environmentEndpoint bool, err error) bool {
	if m.server != nil || m.unverified || server == nil || caller.Err() != nil || environmentEndpoint {
		return false
	}
	if m.activate == nil && runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return false
	}
	return errors.Is(err, fs.ErrNotExist) && !errors.Is(err, listen.ErrServerUntrusted)
}

// activationRetry and activationRetryMax bound how often a runtime that fails
// to start is started again: the wait after a failed start begins at
// activationRetry and doubles with each further failure up to
// activationRetryMax.
var activationRetry, activationRetryMax = 5 * time.Second, time.Minute

// startMemory is a Machine's remembered failed start. Every resolver of the
// Machine and of its copies shares it, so a runtime that cannot start is
// started once per retry wait, however many services the program resolves.
type startMemory struct {
	mu      sync.Mutex
	err     error
	retryAt time.Time
	delay   time.Duration
}

// start runs activate within budget, or returns the remembered failure while
// its retry wait lasts. A start that ends with its budget is the caller's
// timeout and is not remembered; any other failure is, and a success clears
// the memory.
func (m *Machine) start(budget context.Context, activate func(context.Context, bootstrap.Selection) error, selection bootstrap.Selection) error {
	memory := m.started
	if memory == nil {
		return activate(budget, selection)
	}
	memory.mu.Lock()
	if memory.err != nil && time.Now().Before(memory.retryAt) {
		err := memory.err
		memory.mu.Unlock()
		return err
	}
	memory.mu.Unlock()
	err := activate(budget, selection)
	memory.mu.Lock()
	defer memory.mu.Unlock()
	switch {
	case err == nil:
		memory.err, memory.delay = nil, 0
	case budget.Err() == nil:
		memory.delay = min(max(2*memory.delay, activationRetry), activationRetryMax)
		memory.err, memory.retryAt = err, time.Now().Add(memory.delay)
	}
	return err
}
