package resolution

import (
	"context"
	"errors"
	"testing"

	wire "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"
)

func TestObservePartialFailureAndSharedBudget(t *testing.T) {
	report := wire.RuntimeObservation{Bootstrap: wire.BootstrapObservation{State: wire.BootstrapStateInstalled}}
	for _, request := range DefaultStatusRequests() {
		report.Capabilities = append(report.Capabilities, wire.CapabilityObservation{Request: request})
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	result, err := observeQueries(ctx, report, func(got context.Context, request wire.ResolveRequest) (wire.ResolveResult, error) {
		if got != ctx {
			t.Fatal("caller context replaced")
		}
		calls++
		if calls == 1 {
			return wire.ResolveResult{Status: wire.ResolutionStatusForbidden}, nil
		}
		cancel()
		<-got.Done()
		return wire.ResolveResult{}, got.Err()
	})
	if !errors.Is(err, context.Canceled) || calls != 2 || result.Capabilities[0].Result.Status != wire.ResolutionStatusForbidden {
		t.Fatalf("%+v %v calls=%d", result, err, calls)
	}
	for _, item := range result.Capabilities[1:] {
		if item.Result != nil {
			t.Fatal("transport error converted to resolver state")
		}
	}
	if result.Bootstrap.State != wire.BootstrapStateInstalled {
		t.Fatal("bootstrap evidence replaced")
	}
}
