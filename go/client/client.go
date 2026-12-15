// Package client supplies service bindings selected by the runtime resolver,
// with a typed accessor for every OA service. The machine binding itself is
// resolution.Machine in go-core; a Machine here holds one and forwards to it.
// Service absence is reported by the requested capability. Discovery performs
// no provider initialization. On Windows, default discovery that finds an
// installation whose runtime endpoint is absent starts that installation's
// runtime once (see bootstrap.ActivateInstalled); with no installation,
// resolution fails with runtime_unavailable.
package client

import (
	"context"
	"sync"

	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"github.com/openabstractions/abstraction-identity/listen"
)

// Machine is a resolution.Machine with the typed service accessors. A nil
// *Machine resolves as Discover().
type Machine struct {
	machine *resolution.Machine
}

// Scope selects where a capability may execute.
type Scope = wire.Scope

const (
	ScopeAny    = wire.ScopeAny
	ScopeLocal  = wire.ScopeLocal
	ScopeRemote = wire.ScopeRemote
)

// ScopeValues returns the supported execution scopes.
func ScopeValues() []Scope { return wire.ScopeValues() }

// Requirements are demands, never fallback preferences. The zero scope means any.
type Requirements = resolution.Requirements

// Binding is one resolved service; see resolution.Binding.
type Binding = resolution.Binding

// ResolutionError is a resolve call that produced no usable service; see
// resolution.Error. Use errors.As to read its Status, capability, contract,
// what was looked for and, through Unwrap, the selection or transport cause.
type ResolutionError = resolution.Error

// ResolutionErrorStatus says why resolution produced no usable service.
type ResolutionErrorStatus = resolution.ErrorStatus

const (
	RuntimeUnavailable   = resolution.RuntimeUnavailable
	InvalidResolution    = resolution.InvalidResolution
	UnsupportedTransport = resolution.UnsupportedTransport
	// UpgradeInProgress is a resolution that found the installed runtime stopped
	// while an installer replaces it; see resolution.UpgradeInProgress.
	UpgradeInProgress = resolution.UpgradeInProgress
)

// CallerObservation is the runtime's answer to ObserveCaller.
type CallerObservation = wire.CallerObservation

// CallerAttribute is one attribute's established proof and platform ceiling.
type CallerAttribute = wire.CallerAttribute

// Discover forwards to resolution.Discover.
func Discover() *Machine { return &Machine{machine: resolution.Discover()} }

// New preserves endpoint-only compatibility for deliberately supplied providers.
// Deprecated: use NewVerified, Discover, or explicitly named NewUnverified.
func New(runtimeEndpoint string) *Machine { return NewUnverified(runtimeEndpoint) }

// NewUnverified forwards to resolution.NewUnverified.
func NewUnverified(runtimeEndpoint string) *Machine {
	return &Machine{machine: resolution.NewUnverified(runtimeEndpoint)}
}

// NewVerified forwards to resolution.NewVerified.
func NewVerified(runtimeEndpoint string, server listen.ServerExpectation) *Machine {
	return &Machine{machine: resolution.NewVerified(runtimeEndpoint, server)}
}

// discovered is the default-discovery Machine that a nil or zero *Machine
// resolves through. Its remembered failed start serves every such resolution
// in the process, as one Discover() would.
var discovered = sync.OnceValue(resolution.Discover)

// core is the resolution.Machine this Machine forwards to.
func (m *Machine) core() *resolution.Machine {
	if m == nil || m.machine == nil {
		return discovered()
	}
	return m.machine
}

// WithProviderTrust forwards to resolution.Machine.WithProviderTrust.
func (m *Machine) WithProviderTrust(policy resolution.ProviderTrust) *Machine {
	return &Machine{machine: m.core().WithProviderTrust(policy)}
}

// ResolveService forwards to resolution.Machine.ResolveService.
func (m *Machine) ResolveService(ctx context.Context, contract string, need Requirements) (Binding, error) {
	return m.core().ResolveService(ctx, contract, need)
}

// ResolveServiceOnMachine forwards to resolution.Machine.ResolveServiceOnMachine.
func (m *Machine) ResolveServiceOnMachine(ctx context.Context, contract string, need Requirements, bindingName string) (Binding, error) {
	return m.core().ResolveServiceOnMachine(ctx, contract, need, bindingName)
}

// DefaultStatusRequests forwards to resolution.DefaultStatusRequests.
func DefaultStatusRequests() []wire.ResolveRequest { return resolution.DefaultStatusRequests() }

// Observe forwards to resolution.Machine.Observe.
func (m *Machine) Observe(ctx context.Context, requests []wire.ResolveRequest, evidence ...wire.BootstrapObservation) (wire.RuntimeObservation, error) {
	return m.core().Observe(ctx, requests, evidence...)
}

// ObserveCaller forwards to resolution.Machine.ObserveCaller.
func (m *Machine) ObserveCaller(ctx context.Context) (CallerObservation, error) {
	return m.core().ObserveCaller(ctx)
}

func (m *Machine) RuntimeProgram(ctx context.Context) (string, error) {
	return m.core().RuntimeProgram(ctx)
}

// DescribeEndpoint forwards to resolution.Machine.DescribeEndpoint.
func (m *Machine) DescribeEndpoint(ctx context.Context, endpoint string) (Description, error) {
	return m.core().DescribeEndpoint(ctx, endpoint)
}

func (m *Machine) resolve(ctx context.Context, capability, contract string, need Requirements) (listen.FrameClient, error) {
	binding, err := m.core().ResolveService(ctx, contract, need)
	if err != nil {
		return listen.FrameClient{}, err
	}
	return binding.Transport(), nil
}
