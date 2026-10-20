package client

import (
	"context"
	rights "github.com/openabstractions/abstraction-rights/go/client"
)

// ResolveRights binds one decision service, authorization@1. Resource
// providers enforce its decisions and require explicit authority to relay
// another caller's subject. The returned Client serves the @1 methods: Decide,
// DecideFor, DecideForAtLeastRevision, Require and ListActionDescriptions
// (rights.Client lists both sets).
func (m *Machine) ResolveRights(ctx context.Context, need Requirements) (*rights.Client, error) {
	endpoint, err := m.resolve(ctx, "abstraction.rights", RightsContract, need)
	if err != nil {
		return nil, err
	}
	return rights.NewWithTransport(endpoint), nil
}

// ResolveRightsOperator selects explicitly configured policy administration.
// Receiving operator authorization remains separate from service resolution.
func (m *Machine) ResolveRightsOperator(ctx context.Context, need Requirements) (*rights.Operator, error) {
	endpoint, err := m.resolve(ctx, "abstraction.rights", RightsOperatorContract, need)
	if err != nil {
		return nil, err
	}
	return rights.NewOperatorWithTransport(endpoint), nil
}

// ResolveRightsSelector selects the typed service, authorization@2,
// explicitly. Absence refuses; no typed request is sent to authorization@1.
// The returned Client serves the @2 methods: ListPermissionDefinitions,
// ListPermissionBundles, CheckBatch, CheckBatchFor and
// CheckLegacyOperationFor. Its @1 methods answer unknown_method.
func (m *Machine) ResolveRightsSelector(ctx context.Context, need Requirements) (*rights.Client, error) {
	endpoint, err := m.resolve(ctx, "abstraction.rights", RightsSelectorContract, need)
	if err != nil {
		return nil, err
	}
	return rights.NewWithTransport(endpoint), nil
}
func (m *Machine) ResolveRightsSelectorOperator(ctx context.Context, need Requirements) (*rights.SelectorOperator, error) {
	endpoint, err := m.resolve(ctx, "abstraction.rights", RightsSelectorOperatorContract, need)
	if err != nil {
		return nil, err
	}
	return rights.NewSelectorOperatorWithTransport(endpoint), nil
}
