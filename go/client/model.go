package client

import (
	"context"
	model "github.com/openabstractions/abstraction-model/go/client"
)

// ResolveModel selects one model lookup service. Its portable result can be
// submitted to a separately resolved download service through the job API.
func (m *Machine) ResolveModel(ctx context.Context, need Requirements) (*model.Client, error) {
	endpoint, err := m.resolve(ctx, "abstraction.model", ModelContract, need)
	if err != nil {
		return nil, err
	}
	return model.NewWithTransport(endpoint), nil
}

// ResolveModelCatalog selects the model catalogue service: Fit ranks the
// release-curated models for one use against this machine and what runtimes
// already serve. The returned client's Fit is the call it binds.
func (m *Machine) ResolveModelCatalog(ctx context.Context, need Requirements) (*model.Client, error) {
	endpoint, err := m.resolve(ctx, "abstraction.model", ModelCatalogContract, need)
	if err != nil {
		return nil, err
	}
	return model.NewWithTransport(endpoint), nil
}
