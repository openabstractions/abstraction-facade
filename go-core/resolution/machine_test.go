package resolution

import (
	wire "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"
	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	"testing"
)

func TestResolveOnMachineKeepsExactPlacement(t *testing.T) {
	ref := func(provider string, scope wire.Scope) wire.ServiceReference {
		return wire.ServiceReference{Provider: provider, Capability: "fixture", Contract: "fixture/read@1", Scope: scope, Transport: LocalTransport, Endpoint: provider, Guarantees: []string{}}
	}
	catalog, err := resolverhost.New([]resolverhost.Candidate{
		{Reference: ref("local", wire.ScopeLocal), Ready: true},
		{Reference: ref("global-remote", wire.ScopeRemote), Ready: true},
		{Reference: ref("machine-a", wire.ScopeRemote), Machine: "machine-a", Ready: true},
		{Reference: ref("machine-b", wire.ScopeRemote), Machine: "machine-b", Ready: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := catalog.ForCaller(func(wire.ServiceReference) bool { return true })
	client := wire.NewResolverClient(&wire.ResolverDispatcher{Handler: r})
	request := wire.ResolveRequest{Capability: "fixture", Contracts: []string{"fixture/read@1"}, Guarantees: []string{}, Scope: wire.ScopeAny}
	for _, test := range []struct {
		name     string
		scope    wire.Scope
		status   wire.ResolutionStatus
		provider string
	}{
		{"", wire.ScopeAny, wire.ResolutionStatusResolved, "local"},
		{"", wire.ScopeRemote, wire.ResolutionStatusResolved, "global-remote"},
		{"machine-b", wire.ScopeAny, wire.ResolutionStatusResolved, "machine-b"},
		{"machine-a", wire.ScopeRemote, wire.ResolutionStatusResolved, "machine-a"},
		{"missing", wire.ScopeAny, wire.ResolutionStatusUnavailable, ""},
		{"machine-a", wire.ScopeLocal, wire.ResolutionStatusInvalidRequest, ""},
		{"bad name", wire.ScopeRemote, wire.ResolutionStatusInvalidRequest, ""},
	} {
		request.Scope = test.scope
		result, err := client.ResolveOnMachine(request, test.name)
		if err != nil || result.Status != test.status {
			t.Fatalf("%q/%s: %+v %v", test.name, test.scope, result, err)
		}
		if test.provider == "" {
			if result.Reference != nil {
				t.Fatalf("refusal disclosed reference: %+v", result)
			}
		} else if result.Reference == nil || result.Reference.Provider != test.provider {
			t.Fatalf("selected %+v, want %s", result, test.provider)
		}
	}
	request.Scope = wire.ScopeRemote
	denied, _ := catalog.ForCaller(func(wire.ServiceReference) bool { return false }).ResolveOnMachine(request, "machine-a")
	if denied.Status != wire.ResolutionStatusForbidden || denied.Reference != nil {
		t.Fatalf("denied %+v", denied)
	}
	request.Contracts = []string{"fixture/write@1"}
	incompatible, _ := r.ResolveOnMachine(request, "machine-a")
	if incompatible.Status != wire.ResolutionStatusIncompatible || incompatible.Reference != nil {
		t.Fatalf("incompatible %+v", incompatible)
	}
}
