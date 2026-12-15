package resolution

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	wire "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"
	"github.com/openabstractions/abstraction-identity/listen"
)

// Machine binds versioned service contracts through the runtime resolver on
// this machine. Service absence is reported by the requested capability.
// Discovery performs no provider initialization. On Windows and Linux,
// default discovery that finds an installation whose runtime endpoint is
// absent starts that installation's runtime once (see
// bootstrap.ActivateInstalled); with no installation, resolution fails with
// runtime_unavailable.
type Machine struct {
	endpoint      string
	server        *listen.ServerExpectation
	unverified    bool
	providerTrust ProviderTrust
	// Private seam for isolated installation-selection fixtures.
	selectInstalled func(context.Context) (bootstrap.Selection, error)
	// Private seam for isolated activation fixtures.
	activate func(context.Context, bootstrap.Selection) error
	// started remembers a failed start of the installed runtime for every
	// resolver of this Machine and its copies (machine_activation.go).
	started *startMemory
}

// ServiceResolver binds one exact versioned contract. *Machine implements it;
// a service package that adopts itself accepts any ServiceResolver.
type ServiceResolver interface {
	ResolveService(ctx context.Context, contract string, need Requirements) (Binding, error)
}

// Discover selects registered installation evidence before contacting the resolver.
// Unsupported installation proof is returned explicitly. No unverified fallback.
// Resolve* methods query actual registrations and preserve typed refusals.
func Discover() *Machine { return &Machine{started: &startMemory{}} }

// Requirements are demands, never fallback preferences. The zero scope means any.
type Requirements struct {
	Guarantees []string
	Scope      wire.Scope
}

// NewUnverified selects endpoint-only compatibility. It authenticates no server.
// An empty endpoint uses the existing bootstrap location convention.
func NewUnverified(runtimeEndpoint string) *Machine {
	return &Machine{endpoint: runtimeEndpoint, unverified: true}
}

// NewVerified binds an explicit resolver endpoint to independent caller-supplied
// trust evidence. Providers inherit the same-runtime identity profile unless
// WithProviderTrust supplies an independent policy for a different host.
func NewVerified(runtimeEndpoint string, server listen.ServerExpectation) *Machine {
	if server.Process != nil {
		process := *server.Process
		server.Process = &process
	}
	return &Machine{endpoint: runtimeEndpoint, server: &server}
}

// WithProviderTrust returns a binding factory with independent provider policy.
// The default verified profile expects providers hosted by the selected runtime.
func (m *Machine) WithProviderTrust(policy ProviderTrust) *Machine {
	copy := *m
	copy.providerTrust = policy
	return &copy
}

// resolverSelection also names what it looked for, so a failure can say it.
// The reported bool is true only when the selected installation's endpoint
// came from ABSTRACTION_RUNTIME_ENDPOINT rather than its own registration;
// resolveActivating treats that endpoint as explicit, like m.server and
// m.unverified, and never activates on its absence.
func (m *Machine) resolverSelection(ctx context.Context) (*Client, *listen.ServerExpectation, bool, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, false, "", err
	}
	if m.server != nil {
		return NewVerifiedClient(m.endpoint, 0, *m.server), m.server, false, "the explicit endpoint " + m.endpoint, nil
	}
	if m.unverified {
		endpoint := m.endpoint
		if endpoint == "" {
			var err error
			endpoint, err = CheckedDefaultEndpoint()
			if err != nil {
				return nil, nil, false, "the installed runtime", err
			}
			return NewUnverifiedClient(endpoint, 0), nil, false, "the installed runtime at " + endpoint, nil
		}
		return NewUnverifiedClient(endpoint, 0), nil, false, "the explicit endpoint " + endpoint, nil
	}
	selectInstalled := m.selectInstalled
	if selectInstalled == nil {
		selectInstalled = bootstrap.SelectInstalled
	}
	selected, err := selectInstalled(ctx)
	if err != nil {
		return nil, nil, false, "the installed runtime", err
	}
	return NewVerifiedClient(selected.Endpoint, 0, selected.Server), &selected.Server, selected.EndpointFromEnvironment, "the installed runtime at " + selected.Endpoint, nil
}

// Binding is one resolved service: the transport a capability client calls
// through, and the reference naming the provider that answered.
type Binding struct {
	transport listen.FrameClient
	reference wire.ServiceReference
}

// Transport is the bound connection a capability client is constructed with.
func (b Binding) Transport() listen.FrameClient { return b.transport }

// Reference names the provider the runtime selected for this binding, with the
// capability, contract, guarantees, scope, transport and endpoint it answered
// with. It is read-only: each call returns an independent copy, and the
// reference grants nothing.
func (b Binding) Reference() wire.ServiceReference {
	reference := b.reference
	reference.Guarantees = slices.Clone(b.reference.Guarantees)
	return reference
}

// ResolveService binds one exact versioned contract identity and returns the
// binding with the reference the runtime returned. The capability is the
// contract's own prefix, as abstraction.facade/resolver@1 names it. Use it
// where an application names the provider that served it; the capability
// accessors below bind the same way and construct their typed client.
func (m *Machine) ResolveService(ctx context.Context, contract string, need Requirements) (Binding, error) {
	capability, profile, found := strings.Cut(contract, "/")
	if !found || capability == "" || profile == "" {
		return Binding{}, errors.New("invalid resolution requirements")
	}
	transport, reference, err := m.resolveReference(ctx, capability, contract, need)
	if err != nil {
		return Binding{}, err
	}
	return Binding{transport: transport, reference: reference}, nil
}

// ResolveServiceOnMachine retains an exact paired-machine selection. Empty
// bindingName uses the existing service resolution and activation behavior.
func (m *Machine) ResolveServiceOnMachine(caller context.Context, contract string, need Requirements, bindingName string) (Binding, error) {
	if bindingName == "" {
		return m.ResolveService(caller, contract, need)
	}
	capability, profile, found := strings.Cut(contract, "/")
	if !found || capability == "" || profile == "" {
		return Binding{}, errors.New("invalid resolution requirements")
	}
	// The caller's deadline is the whole budget; without one the resolution
	// waits as long as the runtime answers. A runtime proving a
	// program it has not seen before may take seconds on a busy machine.
	ctx := caller
	resolver, server, _, lookedFor, err := m.resolverSelection(ctx)
	if err != nil {
		return Binding{}, Unreachable(caller, err, capability, contract, lookedFor)
	}
	if need.Scope == 0 {
		need.Scope = wire.ScopeAny
	}
	request := wire.ResolveRequest{Capability: capability, Contracts: []string{contract}, Guarantees: need.Guarantees, Scope: need.Scope}
	result, err := resolver.ResolveOnMachine(ctx, request, bindingName)
	if err != nil {
		return Binding{}, Unreachable(caller, err, capability, contract, lookedFor)
	}
	if result.Status != wire.ResolutionStatusResolved {
		return Binding{}, &Error{Status: ErrorStatus(result.Status.String()), Capability: capability, Contract: contract, LookedFor: lookedFor}
	}
	transport, err := BindLocal(ctx, *result.Reference, server, m.providerTrust)
	if err != nil {
		return Binding{}, err
	}
	return Binding{transport: transport, reference: *result.Reference}, nil
}

// resolveReference also returns the selected reference, for bindings whose
// callers persist the selection for restart.
//
// Every outcome that yields no service is a *Error: no runtime
// selected or reached (RuntimeUnavailable), the resolver's refusal, an invalid
// answer, or a reference this binding cannot use. The caller's cancellation,
// and a context already done on entry, stay the context error.
func (m *Machine) resolveReference(caller context.Context, capability, contract string, need Requirements) (listen.FrameClient, wire.ServiceReference, error) {
	if err := caller.Err(); err != nil {
		return listen.FrameClient{}, wire.ServiceReference{}, err
	}
	// The caller's deadline is the whole budget; without one the resolution
	// waits as long as the runtime answers.
	ctx := caller
	resolver, server, environmentEndpoint, lookedFor, err := m.resolverSelection(ctx)
	if err != nil {
		return listen.FrameClient{}, wire.ServiceReference{}, Unreachable(caller, err, capability, contract, lookedFor)
	}

	if need.Scope == 0 {
		need.Scope = wire.ScopeAny
	}
	request := wire.ResolveRequest{Capability: capability, Contracts: []string{contract}, Guarantees: need.Guarantees, Scope: need.Scope}
	result, ctx, cancelActivated, err := m.resolveActivating(caller, ctx, resolver, server, environmentEndpoint, request, capability, contract, lookedFor)
	defer cancelActivated()
	var activation *Error
	if errors.As(err, &activation) && activation.Status == UpgradeInProgress {
		return listen.FrameClient{}, wire.ServiceReference{}, err
	}
	if err != nil {
		return listen.FrameClient{}, wire.ServiceReference{}, Unreachable(caller, err, capability, contract, lookedFor)
	}
	if result.Status != wire.ResolutionStatusResolved {
		return listen.FrameClient{}, wire.ServiceReference{}, &Error{Status: ErrorStatus(result.Status.String()), Capability: capability, Contract: contract, LookedFor: lookedFor}
	}
	if (result.Reference.Scope != wire.ScopeLocal && result.Reference.Scope != wire.ScopeRemote) || result.Reference.Transport != LocalTransport {
		return listen.FrameClient{}, wire.ServiceReference{}, &Error{Status: UnsupportedTransport, Capability: capability, Contract: contract, LookedFor: lookedFor,
			Scope: result.Reference.Scope, Transport: result.Reference.Transport}
	}
	endpoint, err := BindLocal(ctx, *result.Reference, server, m.providerTrust)
	return endpoint, *result.Reference, err
}

// DescribeEndpoint calls abstraction.facade/endpoint@1 Describe on a local
// endpoint: the services it hosts and each one's readiness. It is an operator
// diagnostic. The endpoint is a platform endpoint path, and the connection
// requires no particular server program; a registry binds the declared
// program itself.
func (m *Machine) DescribeEndpoint(ctx context.Context, endpoint string) (wire.Description, error) {
	if err := ctx.Err(); err != nil {
		return wire.Description{}, err
	}
	transport := listen.FrameClient{Endpoint: endpoint, MaxFrame: 1 << 20}
	return wire.NewEndpointClient(transport.WithContext(ctx)).Describe()
}

// RestoreBinding binds a saved reference to contract again without asking
// the resolver. The reference is checked as a resolved one is: it has the
// shape of a registration and names contract and its capability. It is
// authenticated as resolved discovery would authenticate it: the Machine's
// installation expectation (Discover or NewVerified), or its
// WithProviderTrust policy. A selection failure is the resolution error for
// the contract.
func (m *Machine) RestoreBinding(ctx context.Context, contract string, ref wire.ServiceReference) (Binding, error) {
	capability, _, _ := strings.Cut(contract, "/")
	if !validReference(ref) || ref.Contract != contract || ref.Capability != capability {
		return Binding{}, &Error{Status: InvalidResolution, Capability: capability, Contract: contract, LookedFor: "the saved reference to " + ref.Endpoint,
			Err: errors.New("the saved reference names another service or is incomplete")}
	}
	_, server, _, lookedFor, err := m.resolverSelection(ctx)
	if err != nil {
		return Binding{}, Unreachable(ctx, err, capability, contract, lookedFor)
	}
	transport, err := BindLocal(ctx, ref, server, m.providerTrust)
	if err != nil {
		return Binding{}, err
	}
	return Binding{transport: transport, reference: ref}, nil
}

// RuntimeProgram is the program of the runtime this machine verifies: the
// explicit server expectation, or the selected installation's. An unverified
// machine names none and answers an error.
func (m *Machine) RuntimeProgram(ctx context.Context) (string, error) {
	_, server, _, _, err := m.resolverSelection(ctx)
	if err != nil {
		return "", err
	}
	if server == nil || server.Program == "" {
		return "", errors.New("facade: an unverified runtime names no program")
	}
	return server.Program, nil
}
