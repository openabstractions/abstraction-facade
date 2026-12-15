package runtime

import (
	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
)

func (h *Host) addSelectorRightsCandidates(options Options, readable bool) {
	if h.rights == nil || !h.rights.SelectorAvailable() {
		return
	}
	contracts := []string{"abstraction.rights/authorization@2"}
	if options.RightsOperator != nil {
		contracts = append(contracts, "abstraction.rights/operator@2")
	}
	for _, contract := range contracts {
		ready := readable && h.rights.SelectorAvailable()
		if contract == "abstraction.rights/operator@2" {
			ready = ready && h.rights.SelectorOperatorAvailable()
		}
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: ready, Reference: wire.ServiceReference{Provider: "openabstractions.user-runtime", Capability: "abstraction.rights", Contract: contract, Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.RightsEndpoint, Guarantees: []string{}}})
	}
}
