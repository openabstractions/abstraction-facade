package client

import (
	"context"
	"time"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"github.com/openabstractions/abstraction-identity/listen"
)

// RegistryContract is the runtime's provider registry profile.
const RegistryContract = "abstraction.facade/registry@1"
const RegistryV2Contract = "abstraction.facade/registry@2"

// Registry calls abstraction.facade/registry@1: the provider declarations a
// person placed in the runtime and the runtime's reading of each. It is an
// operator tool; applications resolve and never read it. Each call is a rights
// decision the runtime makes for this program (provider.manage).
type Registry struct{ transport listen.FrameClient }
type RegistryV2 struct{ transport listen.FrameClient }

// ResolveRegistry binds the selected runtime's provider registry.
func (m *Machine) ResolveRegistry(ctx context.Context, need Requirements) (*Registry, error) {
	endpoint, err := m.resolve(ctx, "abstraction.facade", RegistryContract, need)
	if err != nil {
		return nil, err
	}
	// Observe waits up to 30 seconds inside one call.
	return &Registry{transport: endpoint.WithDefaults(35*time.Second, 1<<20)}, nil
}

// ResolveRegistryV2 binds the registry profile that carries per-profile
// supported extension inventories and explicit remote server pins. Remote
// edits require this version; callers must never retry them through Registry.
func (m *Machine) ResolveRegistryV2(ctx context.Context, need Requirements) (*RegistryV2, error) {
	endpoint, err := m.resolve(ctx, "abstraction.facade", RegistryV2Contract, need)
	if err != nil {
		return nil, err
	}
	return &RegistryV2{transport: endpoint.WithDefaults(35*time.Second, 1<<20)}, nil
}

func (r *RegistryV2) client(ctx context.Context) (*wire.RegistryV2Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return wire.NewRegistryV2Client(r.transport.WithContext(ctx)), nil
}

func (r *RegistryV2) Declarations(ctx context.Context) (wire.DeclarationListV2, error) {
	c, err := r.client(ctx)
	if err != nil {
		return wire.DeclarationListV2{}, err
	}
	return c.Declarations()
}

func (r *RegistryV2) Declare(ctx context.Context, expectedRevision string, declaration wire.DeclarationWithExtensions) (wire.DeclarationChange, error) {
	c, err := r.client(ctx)
	if err != nil {
		return wire.DeclarationChange{}, err
	}
	return c.Declare(expectedRevision, declaration)
}

func (r *RegistryV2) Withdraw(ctx context.Context, expectedRevision, name string) (wire.DeclarationChange, error) {
	c, err := r.client(ctx)
	if err != nil {
		return wire.DeclarationChange{}, err
	}
	return c.Withdraw(expectedRevision, name)
}

func (r *RegistryV2) Observe(ctx context.Context, cursor string, wait time.Duration) (wire.DeclarationObservationV2, error) {
	c, err := r.client(ctx)
	if err != nil {
		return wire.DeclarationObservationV2{}, err
	}
	return c.Observe(cursor, wait.Milliseconds())
}

// DeclarationsPinned uses the explicit complete-metadata method; unsupported methods
// return their transport refusal without an old-method fallback.
func (r *RegistryV2) DeclarationsPinned(ctx context.Context) (wire.PinnedDeclarationList, error) {
	c, err := r.client(ctx)
	if err != nil {
		return wire.PinnedDeclarationList{}, err
	}
	return c.DeclarationsPinned()
}

// DeclarePinned uses the explicit complete-metadata method; unsupported methods
// return their transport refusal without an old-method fallback.
func (r *RegistryV2) DeclarePinned(ctx context.Context, expectedRevision string, declaration wire.PinnedDeclaration) (wire.DeclarationChange, error) {
	c, err := r.client(ctx)
	if err != nil {
		return wire.DeclarationChange{}, err
	}
	return c.DeclarePinned(expectedRevision, declaration)
}

// ReplacePinned uses the explicit complete-metadata method; unsupported methods
// return their transport refusal without an old-method fallback.
func (r *RegistryV2) ReplacePinned(ctx context.Context, expectedRevision string, declaration wire.PinnedDeclaration) (wire.DeclarationChange, error) {
	c, err := r.client(ctx)
	if err != nil {
		return wire.DeclarationChange{}, err
	}
	return c.ReplacePinned(expectedRevision, declaration)
}

// ObservePinned uses the explicit complete-metadata method; unsupported methods
// return their transport refusal without an old-method fallback.
func (r *RegistryV2) ObservePinned(ctx context.Context, cursor string, wait time.Duration) (wire.PinnedDeclarationObservation, error) {
	c, err := r.client(ctx)
	if err != nil {
		return wire.PinnedDeclarationObservation{}, err
	}
	return c.ObservePinned(cursor, wait.Milliseconds())
}

// Standings reads the runtime's product standing of every declaration
// (A-SEC6). An earlier registry@2 answers unknown_method; a caller then reads
// every declaration as third_party.
func (r *RegistryV2) Standings(ctx context.Context) (wire.ProviderStandingList, error) {
	c, err := r.client(ctx)
	if err != nil {
		return wire.ProviderStandingList{}, err
	}
	return c.Standings()
}

// ShippedDeclaration reports whether standings give the declaration product
// standing: an entry of its name and program reads product. A declaration
// the list does not carry, or carries under another program, reads as
// third_party.
func ShippedDeclaration(standings []wire.ProviderStanding, declaration wire.Declaration) bool {
	for _, s := range standings {
		if s.Name == declaration.Name && s.Program == declaration.Program {
			return s.Standing == wire.ProductStandingProduct
		}
	}
	return false
}

func (r *Registry) client(ctx context.Context) (*wire.RegistryClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return wire.NewRegistryClient(r.transport.WithContext(ctx)), nil
}

// Declarations reads every declaration, its reading and the revision edits take.
func (r *Registry) Declarations(ctx context.Context) (DeclarationList, error) {
	c, err := r.client(ctx)
	if err != nil {
		return DeclarationList{}, err
	}
	return c.Declarations()
}

// Declare adds one declaration at the listed revision.
func (r *Registry) Declare(ctx context.Context, expectedRevision string, declaration Declaration) (DeclarationChange, error) {
	c, err := r.client(ctx)
	if err != nil {
		return DeclarationChange{}, err
	}
	return c.Declare(expectedRevision, declaration)
}

// Withdraw removes one declaration at the listed revision.
func (r *Registry) Withdraw(ctx context.Context, expectedRevision, name string) (DeclarationChange, error) {
	c, err := r.client(ctx)
	if err != nil {
		return DeclarationChange{}, err
	}
	return c.Withdraw(expectedRevision, name)
}

// Observe waits up to wait for the declarations or their readings to differ
// from cursor; an empty cursor reads at once.
func (r *Registry) Observe(ctx context.Context, cursor string, wait time.Duration) (DeclarationObservation, error) {
	c, err := r.client(ctx)
	if err != nil {
		return DeclarationObservation{}, err
	}
	return c.Observe(cursor, wait.Milliseconds())
}

// DescribeEndpoint calls abstraction.facade/endpoint@1 Describe on a local
// endpoint: the services it hosts and each one's readiness. It is an operator
// diagnostic. The endpoint is a platform endpoint path, and the connection
// requires no particular server program; a registry binds the declared
// program itself.
func (m *Machine) DescribeEndpoint(ctx context.Context, endpoint string) (Description, error) {
	if err := ctx.Err(); err != nil {
		return Description{}, err
	}
	transport := listen.FrameClient{Endpoint: endpoint, Timeout: 5 * time.Second, MaxFrame: 1 << 20}
	return wire.NewEndpointClient(transport.WithContext(ctx)).Describe()
}
