package client

import (
	"context"
	"errors"
	"testing"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	"github.com/openabstractions/abstraction-facade/go-core/resolution"
)

// A nil *Machine held as a resolution.ServiceResolver, as the logging
// package's Options.Machine holds it, resolves through default discovery.
// Every nil or zero Machine shares one discovered Machine, so a failed start
// is remembered across their resolutions as it is for one Discover().
func TestNilMachineResolvesThroughOneDefaultDiscovery(t *testing.T) {
	var resolver resolution.ServiceResolver = (*Machine)(nil)
	// The test's per-user folders hold no installation.
	_, err := resolver.ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{Scope: ScopeLocal})
	var refused *ResolutionError
	if !errors.As(err, &refused) || refused.Status != RuntimeUnavailable || !errors.Is(err, bootstrap.ErrNoTrustedInstallation) {
		t.Fatalf("nil Machine: %v", err)
	}
	var none *Machine
	if none.core() != none.core() || new(Machine).core() != none.core() {
		t.Fatal("nil and zero Machines resolve through separate discoveries, each with its own start memory")
	}
}
