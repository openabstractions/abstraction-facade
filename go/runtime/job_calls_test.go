package runtime

import (
	"context"
	"testing"

	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"github.com/openabstractions/abstraction-facade/go/client"
	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
)

// jobCalls is a resolved or restored job binding with the generated clients
// of both job contracts over its transport.
type jobCalls struct{ client.Binding }

func (j jobCalls) acceptance(ctx context.Context) *api.RecoverableAcceptanceClient {
	return api.NewRecoverableAcceptanceClient(j.Transport()).WithContext(ctx)
}

func (j jobCalls) operations(ctx context.Context) *api.OperationControlClient {
	return api.NewOperationControlClient(j.Transport()).WithContext(ctx)
}

// savedJobCalls binds the job endpoint an application saved, as it does after
// a restart, without asking the resolver.
func savedJobCalls(t *testing.T, ctx context.Context, endpoint string) jobCalls {
	t.Helper()
	ref := wire.ServiceReference{Provider: "saved-jobs", Capability: "abstraction.job", Contract: client.JobOperationsContract, Scope: wire.ScopeLocal,
		Transport: resolution.LocalTransport, Endpoint: endpoint}
	binding, err := client.New(endpoint).RestoreBinding(ctx, client.JobOperationsContract, ref)
	if err != nil {
		t.Fatal(err)
	}
	return jobCalls{binding}
}
