package client

import (
	"context"
	"time"

	registration "github.com/openabstractions/abstraction-facade/go/abstraction/facade/registration"
	"github.com/openabstractions/abstraction-identity/listen"
)

const RegistryV3Contract = "abstraction.facade/registry@3"

// RegistryV3 binds the shared program directory. The generated client owns its
// wire; this adapter supplies a separate context for each caller operation.
type RegistryV3 struct{ transport listen.FrameClient }

func (m *Machine) ResolveRegistryV3(ctx context.Context, need Requirements) (*RegistryV3, error) {
	endpoint, err := m.resolve(ctx, "abstraction.facade", RegistryV3Contract, need)
	if err != nil {
		return nil, err
	}
	return &RegistryV3{transport: endpoint.WithDefaults(35*time.Second, listen.DefaultMaxFrame)}, nil
}

func (r *RegistryV3) client(ctx context.Context) (*registration.RegistryV3Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return registration.NewRegistryV3Client(r.transport.WithContext(ctx)), nil
}

func (r *RegistryV3) Registrations(ctx context.Context, cursor string, limit int64) (registration.Page, error) {
	c, err := r.client(ctx)
	if err != nil {
		return registration.Page{}, err
	}
	return c.Registrations(cursor, limit)
}

func (r *RegistryV3) Register(ctx context.Context, spec registration.RegistrationSpec) (registration.Change, error) {
	c, err := r.client(ctx)
	if err != nil {
		return registration.Change{}, err
	}
	return c.Register(spec)
}

func (r *RegistryV3) Replace(ctx context.Context, expectedRevision string, spec registration.RegistrationSpec) (registration.Change, error) {
	c, err := r.client(ctx)
	if err != nil {
		return registration.Change{}, err
	}
	return c.Replace(expectedRevision, spec)
}

func (r *RegistryV3) Remove(ctx context.Context, expectedRevision string, facet registration.FacetReference) (registration.Change, error) {
	c, err := r.client(ctx)
	if err != nil {
		return registration.Change{}, err
	}
	return c.Remove(expectedRevision, facet)
}

func (r *RegistryV3) SetEnabled(ctx context.Context, expectedRevision string, facet registration.FacetReference, enabled bool) (registration.Change, error) {
	c, err := r.client(ctx)
	if err != nil {
		return registration.Change{}, err
	}
	return c.SetEnabled(expectedRevision, facet, enabled)
}

func (r *RegistryV3) Observe(ctx context.Context, cursor string, wait time.Duration) (registration.Page, error) {
	c, err := r.client(ctx)
	if err != nil {
		return registration.Page{}, err
	}
	return c.Observe(cursor, wait.Milliseconds())
}
