package client

import (
	"context"
	"github.com/openabstractions/abstraction-identity/listen"
	"unicode/utf8"

	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
)

// InventoryClient reads this caller's accepted work through one fixed service.
// Cursors are transient and scoped by the receiving service. A gap requires an
// explicit new traversal; callers deduplicate operation IDs across changing pages.
type InventoryClient struct{ binding *JobsClient }

func NewJobInventory(endpoint string, options JobsOptions) (*InventoryClient, error) {
	return NewJobInventoryWithTransport(listen.FrameClient{Endpoint: endpoint}, options)
}

// NewJobInventoryWithTransport retains the configured service transport.
func NewJobInventoryWithTransport(transport listen.FrameClient, options JobsOptions) (*InventoryClient, error) {
	c, err := NewJobsWithTransport(transport, options)
	if err != nil {
		return nil, err
	}
	return &InventoryClient{binding: c}, nil
}

// resolvedJobInventory is the client ResolveJobInventory returns (idl/sdk_names.tsv).
func resolvedJobInventory(b Binding, need Requirements) (*InventoryClient, error) {
	return NewJobInventoryWithTransport(b.Transport(), JobsOptions{RequiredGuarantees: need.Guarantees})
}

func (c *InventoryClient) ListWork(ctx context.Context, cursor string, limit int64) (api.InventoryPage, error) {
	if limit < 1 || limit > 64 || len(cursor) > 128 || !utf8.ValidString(cursor) {
		return api.InventoryPage{}, jobError("invalid_request", "inventory cursor or limit out of range")
	}
	p, err := api.NewJobInventoryClient(jobCall{ctx, c.binding.transport}).ListWork(cursor, limit)
	if err != nil {
		return api.InventoryPage{}, err
	}
	if err = c.validate(p, cursor, limit); err != nil {
		return api.InventoryPage{}, err
	}
	return p, nil
}

func (c *InventoryClient) validate(p api.InventoryPage, cursor string, limit int64) error {
	invalid := func() error { return jobError("invalid_inventory", "inconsistent inventory page") }
	if p.Outcome != api.InventoryOutcomePage {
		if !p.Outcome.Known() || len(p.Snapshots) != 0 || p.Next != "" || p.Complete {
			return invalid()
		}
		return nil
	}
	if int64(len(p.Snapshots)) > limit || len(p.Next) > 128 || !utf8.ValidString(p.Next) || p.Complete && p.Next != "" || !p.Complete && (p.Next == "" || p.Next == cursor) {
		return invalid()
	}
	// Validate the whole page before pinning an owner on the reusable binding.
	check := &JobsClient{}
	seen := map[string]bool{}
	for i := range p.Snapshots {
		s := &p.Snapshots[i]
		if err := jobIdentity(s.Receipt.Identity); err != nil {
			return invalid()
		}
		if err := check.validateObservation(api.ObservationResult{Outcome: api.ObservationOutcomeObserved, Snapshot: s}, s.Receipt.Identity); err != nil {
			return invalid()
		}
		if seen[s.Receipt.OperationID] {
			return invalid()
		}
		seen[s.Receipt.OperationID] = true
	}
	if check.owner != "" {
		return c.binding.bindOwner(check.owner)
	}
	return nil
}

// ObserveInventory waits at most waitMS for a change ListWork would answer
// differently for this caller (JOB-N4). It carries no records: on changed the
// caller lists again. An empty after answers changed at once; on gap the
// caller restarts with an empty after. An earlier provider's unknown_method
// reads as a service error with code unsupported.
func (c *InventoryClient) ObserveInventory(ctx context.Context, after string, waitMS int64) (api.InventoryObservation, error) {
	if waitMS < 0 || waitMS > 30000 || !workCursor(after) {
		return api.InventoryObservation{}, jobError("invalid_observation", "invalid inventory observation bounds")
	}
	o, err := api.NewJobInventoryClient(jobCall{ctx, c.binding.followTransport(waitMS)}).ObserveInventory(after, waitMS)
	return inventoryObservation(o, err, after)
}

// inventoryObservation reads an earlier provider's unknown_method as code
// unsupported, as the Python, Rust and C++ facades do, and holds an answer to
// its outcome's cursor rule.
func inventoryObservation(o api.InventoryObservation, err error, after string) (api.InventoryObservation, error) {
	if unknownMethod(err) {
		return api.InventoryObservation{}, jobError("unsupported", "the provider predates inventory observation")
	}
	if err != nil {
		return api.InventoryObservation{}, err
	}
	return o, validInventoryObservation(o, after)
}

// validInventoryObservation holds an answer to its outcome's cursor rule.
func validInventoryObservation(o api.InventoryObservation, after string) error {
	valid := o.Outcome.Known() && workCursor(o.Next)
	switch o.Outcome {
	case api.InventoryObservationOutcomeChanged:
		valid = valid && o.Next != "" && o.Next != after
	case api.InventoryObservationOutcomeUnchanged, api.InventoryObservationOutcomeGap:
		valid = valid && after != "" && o.Next == after
	default:
		valid = valid && o.Next == ""
	}
	if !valid {
		return jobError("invalid_observation", "inconsistent inventory observation")
	}
	return nil
}
