package client

import (
	"context"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/machines"
	"github.com/openabstractions/abstraction-identity/listen"
	"time"
)

const MachineControlContract = "abstraction.facade/machines@1"

// MachineControl is the native operator's local pairing control. Starting an
// operation prepares its exact directions; the runtime's native question owns
// person consent. A transport error never authorizes an automatic Enter retry.
type MachineControl struct{ transport listen.FrameClient }

func (m *Machine) ResolveMachineControl(ctx context.Context, need Requirements) (*MachineControl, error) {
	endpoint, err := m.resolve(ctx, "abstraction.facade", MachineControlContract, need)
	if err != nil {
		return nil, err
	}
	return &MachineControl{transport: endpoint.WithDefaults(35*time.Second, 1<<20)}, nil
}
func (m *MachineControl) client(ctx context.Context) (*wire.MachineControlClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return wire.NewMachineControlClient(m.transport.WithContext(ctx)), nil
}
func (m *MachineControl) StartOffer(ctx context.Context, request wire.MachineRequestIdentity, address string, preparation wire.MachinePreparation) (wire.MachineStart, error) {
	c, e := m.client(ctx)
	if e != nil {
		return wire.MachineStart{}, e
	}
	return c.StartOffer(request, address, preparation)
}
func (m *MachineControl) Enter(ctx context.Context, request wire.MachineRequestIdentity, code string, preparation wire.MachinePreparation) (wire.MachineStart, error) {
	c, e := m.client(ctx)
	if e != nil {
		return wire.MachineStart{}, e
	}
	return c.Enter(request, code, preparation)
}
func (m *MachineControl) Observe(ctx context.Context, id, after string, wait time.Duration) (wire.MachineObservation, error) {
	c, e := m.client(ctx)
	if e != nil {
		return wire.MachineObservation{}, e
	}
	return c.Observe(id, after, wait.Milliseconds())
}
func (m *MachineControl) Cancel(ctx context.Context, id string) (wire.MachineCancellation, error) {
	c, e := m.client(ctx)
	if e != nil {
		return wire.MachineCancellation{}, e
	}
	return c.Cancel(id)
}
func (m *MachineControl) List(ctx context.Context, cursor string, limit int64) (wire.MachinePage, error) {
	c, e := m.client(ctx)
	if e != nil {
		return wire.MachinePage{}, e
	}
	return c.List(cursor, limit)
}
func (m *MachineControl) Remove(ctx context.Context, revision, key string) (wire.MachineRemoval, error) {
	c, e := m.client(ctx)
	if e != nil {
		return wire.MachineRemoval{}, e
	}
	return c.Remove(revision, key)
}
