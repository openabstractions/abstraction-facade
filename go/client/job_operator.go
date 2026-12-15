package client

import (
	"context"
	"slices"
	"unicode/utf8"

	"github.com/openabstractions/abstraction-identity/listen"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
)

// JobOperatorClient lists every program's accepted work and cancels another
// program's operation through one fixed job service
// (abstraction.job/operator@1). The service decides each call by a rights
// rule; this client adds no authority.
type JobOperatorClient struct{ inventory *InventoryClient }

// NewJobOperatorWithTransport retains the configured service transport.
func NewJobOperatorWithTransport(transport listen.FrameClient, options JobsOptions) (*JobOperatorClient, error) {
	inventory, err := NewJobInventoryWithTransport(transport, options)
	if err != nil {
		return nil, err
	}
	return &JobOperatorClient{inventory: inventory}, nil
}

// resolvedJobOperator is the client ResolveJobOperator returns (idl/sdk_names.tsv).
func resolvedJobOperator(b Binding, need Requirements) (*JobOperatorClient, error) {
	return NewJobOperatorWithTransport(b.Transport(), JobsOptions{RequiredGuarantees: need.Guarantees})
}

func (c *JobOperatorClient) wire(ctx context.Context) *api.JobOperatorClient {
	return api.NewJobOperatorClient(jobCall{ctx, c.inventory.binding.transport})
}

// ListAccountWork reads one bounded page of every scope's accepted work.
func (c *JobOperatorClient) ListAccountWork(ctx context.Context, cursor string, limit int64) (api.InventoryPage, error) {
	if limit < 1 || limit > 64 || len(cursor) > 128 {
		return api.InventoryPage{}, jobError("invalid_request", "inventory cursor or limit out of range")
	}
	p, err := c.wire(ctx).ListAccountWork(cursor, limit)
	if err != nil {
		return api.InventoryPage{}, err
	}
	if err = c.inventory.validate(p, cursor, limit); err != nil {
		return api.InventoryPage{}, err
	}
	return p, nil
}

// ListAccountUnits reads one bounded page of every scope's units of work: a
// root job with its descendants, or a parentless group (abstraction-job
// JOB-Y10). An earlier runtime answers a service error with code
// unknown_method.
func (c *JobOperatorClient) ListAccountUnits(ctx context.Context, cursor string, limit int64) (api.WorkUnitPage, error) {
	if limit < 1 || limit > 64 || len(cursor) > 128 {
		return api.WorkUnitPage{}, jobError("invalid_request", "inventory cursor or limit out of range")
	}
	p, err := c.wire(ctx).ListAccountUnits(cursor, limit)
	if err != nil {
		return api.WorkUnitPage{}, err
	}
	invalid := jobError("invalid_inventory", "inconsistent unit page")
	if p.Outcome != api.InventoryOutcomePage {
		if !p.Outcome.Known() || len(p.Units) != 0 || p.Next != "" || p.Complete {
			return api.WorkUnitPage{}, invalid
		}
		return p, nil
	}
	if int64(len(p.Units)) > limit || len(p.Next) > 128 || !utf8.ValidString(p.Next) || p.Complete && p.Next != "" || !p.Complete && (p.Next == "" || p.Next == cursor) {
		return api.WorkUnitPage{}, invalid
	}
	seen := map[string]bool{}
	for _, u := range p.Units {
		if u.Head == "" || seen[u.Head] || !u.State.Known() || u.Operations < 1 || u.Operations > 256 {
			return api.WorkUnitPage{}, invalid
		}
		seen[u.Head] = true
	}
	return p, nil
}

// ReadAccountUnit reads the unit holding this operation id, its nodes depth
// first (abstraction-job JOB-Y10).
func (c *JobOperatorClient) ReadAccountUnit(ctx context.Context, operationID string) (api.WorkTree, error) {
	if operationID == "" || len(operationID) > 128 {
		return api.WorkTree{}, jobError("invalid_request", "operation id out of range")
	}
	result, err := c.wire(ctx).ReadAccountUnit(operationID)
	if err != nil {
		return api.WorkTree{}, err
	}
	if !result.Outcome.Known() || result.Outcome != api.ObservationOutcomeObserved && len(result.Nodes) != 0 {
		return api.WorkTree{}, jobError("invalid_observation", "inconsistent unit observation")
	}
	return result, nil
}

// CancelOperation records cancellation intent on the operation with this
// receipt operation id, whichever program submitted it.
func (c *JobOperatorClient) CancelOperation(ctx context.Context, operationID string) (api.OperatorCancellation, error) {
	if operationID == "" || len(operationID) > 128 {
		return api.OperatorCancellation{}, jobError("invalid_request", "operation id out of range")
	}
	result, err := c.wire(ctx).CancelOperation(operationID)
	if err != nil {
		return api.OperatorCancellation{}, err
	}
	if !slices.Contains(api.OperatorCancellationOutcomeValues(), result.Outcome) {
		return api.OperatorCancellation{}, jobError("invalid_cancellation", "unknown operator cancellation outcome")
	}
	return result, nil
}

// ObserveAccountInventory waits at most waitMS for a change ListAccountWork or
// ListAccountUnits would answer differently (JOB-N4), under the same rule as
// those lists. It carries no records: on changed the caller lists again. An
// empty after answers changed at once; on gap the caller restarts with an
// empty after. An earlier provider's unknown_method reads as a service error
// with code unsupported.
func (c *JobOperatorClient) ObserveAccountInventory(ctx context.Context, after string, waitMS int64) (api.InventoryObservation, error) {
	if waitMS < 0 || waitMS > 30000 || !workCursor(after) {
		return api.InventoryObservation{}, jobError("invalid_observation", "invalid inventory observation bounds")
	}
	o, err := api.NewJobOperatorClient(jobCall{ctx, c.inventory.binding.followTransport(waitMS)}).ObserveAccountInventory(after, waitMS)
	return inventoryObservation(o, err, after)
}
