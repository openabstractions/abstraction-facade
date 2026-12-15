package runtime

import (
	"context"
	"testing"

	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
)

type discoveryApplications struct{}

type discoveryNativeApplications struct {
	discoveryApplications
	contracts []string
}

func (h *discoveryNativeApplications) ApplicationContracts() []string { return h.contracts }

func TestApplicationsNativeProfileRequiresInstalledCapability(t *testing.T) {
	for _, contracts := range [][]string{nil, {"foreign/service@9"}, {"abstraction.facade/applications@3", "abstraction.facade/applications@3"}} {
		h := &Host{}
		h.addApplicationsCandidate(Options{Applications: &discoveryNativeApplications{contracts: contracts}, ApplicationsEndpoint: "one-native-endpoint"})
		want := 1
		if len(contracts) == 2 {
			want = 2
		}
		if len(h.candidates) != want {
			t.Fatalf("contracts %v: %+v", contracts, h.candidates)
		}
		if h.candidates[0].Reference.Contract != ApplicationsContract {
			t.Fatal("legacy profile changed")
		}
		if want == 2 && (h.applicationsV3Index != 1 || h.candidates[1].Reference.Endpoint != "one-native-endpoint") {
			t.Fatal("native profile detached from actual service")
		}
	}
}

func TestApplicationsNativeProfilesAreAdvertisedOnce(t *testing.T) {
	h := &Host{}
	h.addApplicationsCandidate(Options{Applications: &discoveryNativeApplications{contracts: []string{
		"abstraction.facade/applications@3", "abstraction.facade/messages@1",
		"abstraction.facade/messages@1", "foreign/service@9", "abstraction.facade/applications@3",
	}}, ApplicationsEndpoint: "one-native-endpoint"})
	if len(h.candidates) != 3 || h.applicationsV3Index != 1 || h.messagesIndex != 2 {
		t.Fatalf("native discovery repeated or lost an installed capability: %+v", h.candidates)
	}
	for i, contract := range []string{ApplicationsContract, "abstraction.facade/applications@3", "abstraction.facade/messages@1"} {
		if ref := h.candidates[i].Reference; ref.Contract != contract || ref.Endpoint != "one-native-endpoint" {
			t.Fatalf("candidate %d detached from its installed service: %+v", i, ref)
		}
	}
}

func (*discoveryApplications) Serve(context.Context) error { return nil }
func (*discoveryApplications) Close() error                { return nil }

func TestApplicationsDiscoverySeparatesClosedRecordVersion(t *testing.T) {
	h := &Host{}
	h.addApplicationsCandidate(Options{Applications: &discoveryApplications{}, ApplicationsEndpoint: "applications-endpoint"})
	catalog, err := resolverhost.New(h.candidates)
	if err != nil {
		t.Fatal(err)
	}
	resolver := wire.NewResolverClient(&wire.ResolverDispatcher{Handler: catalog.ForCaller(func(wire.ServiceReference) bool { return true })})
	for _, test := range []struct {
		contract string
		found    bool
	}{
		{"abstraction.facade/applications@1", false},
		{"abstraction.facade/applications@2", true},
		{"abstraction.facade/applications@3", false},
	} {
		result, err := resolver.Resolve(wire.ResolveRequest{Capability: "abstraction.facade", Contracts: []string{test.contract}, Guarantees: []string{}, Scope: wire.ScopeLocal})
		if err != nil {
			t.Fatal(err)
		}
		if test.found {
			if result.Reference == nil || result.Reference.Contract != test.contract {
				t.Fatalf("version 2 resolution: %+v", result)
			}
		} else if result.Reference != nil || result.Status != wire.ResolutionStatusIncompatible {
			t.Fatalf("published closed record admitted: %+v", result)
		}
	}
}
