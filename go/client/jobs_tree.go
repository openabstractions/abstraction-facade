package client

import (
	"context"
	"slices"

	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
)

// SubmitSet admits every member or none (abstraction-job JOB-Y2). Each
// member carries this binding's required guarantees, and an accepted answer
// carries one receipt per member, in member order, each validated as Submit's.
func (c *JobsClient) SubmitSet(ctx context.Context, set api.JobSet) (api.SetAcceptance, error) {
	if len(set.Members) == 0 {
		return api.SetAcceptance{}, jobError("invalid_submission", "a set needs at least one member")
	}
	outgoing := set
	outgoing.Members = slices.Clone(set.Members)
	required := make([][]string, len(set.Members))
	for i, m := range set.Members {
		s := m.Submission
		s.RequiredGuarantees = slices.Clone(s.RequiredGuarantees)
		for _, g := range c.required {
			if !slices.Contains(s.RequiredGuarantees, g) {
				s.RequiredGuarantees = append(s.RequiredGuarantees, g)
			}
		}
		outgoing.Members[i].Submission = s
		required[i] = s.RequiredGuarantees
	}
	result, err := c.wire(ctx).SubmitSet(outgoing)
	if err != nil {
		return api.SetAcceptance{}, err
	}
	if result.Outcome != api.AcceptanceOutcomeAccepted {
		if !result.Outcome.Known() || len(result.Receipts) != 0 || result.Group != "" {
			return api.SetAcceptance{}, jobError("invalid_acceptance", "inconsistent set refusal")
		}
		return result, nil
	}
	if len(result.Receipts) != len(set.Members) || (result.Group != "") != set.Group {
		return api.SetAcceptance{}, jobError("invalid_acceptance", "set receipts do not match its members")
	}
	for i := range result.Receipts {
		receipt := result.Receipts[i]
		if err := c.validateResult(api.AcceptanceResult{Outcome: api.AcceptanceOutcomeAccepted, Receipt: &receipt}, set.Members[i].Submission.Identity, required[i]); err != nil {
			return api.SetAcceptance{}, err
		}
	}
	return result, nil
}

// Children lists one page of the direct children of the caller's own
// operation (JOB-Y6).
func (c *JobsClient) Children(ctx context.Context, parent api.RequestIdentity, cursor string) (api.InventoryPage, error) {
	if err := jobIdentity(parent); err != nil {
		return api.InventoryPage{}, err
	}
	return api.NewOperationControlClient(jobCall{ctx, c.transport}).Children(parent, cursor)
}

// Tree observes the caller's own operation with its descendants and their
// rolled-up progress (JOB-Y7).
func (c *JobsClient) Tree(ctx context.Context, id api.RequestIdentity) (api.WorkTree, error) {
	if err := jobIdentity(id); err != nil {
		return api.WorkTree{}, err
	}
	result, err := api.NewOperationControlClient(jobCall{ctx, c.transport}).Tree(id)
	if err != nil {
		return api.WorkTree{}, err
	}
	if !result.Outcome.Known() || result.Outcome != api.ObservationOutcomeObserved && len(result.Nodes) != 0 {
		return api.WorkTree{}, jobError("invalid_observation", "inconsistent tree observation")
	}
	return result, nil
}
