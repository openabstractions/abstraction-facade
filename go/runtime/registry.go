package runtime

import (
	"context"
	"errors"
	"slices"

	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	registration "github.com/openabstractions/abstraction-facade/go/abstraction/facade/registration"
)

// RegistryContract is the provider registry profile a registry service publishes.
const RegistryContract = "abstraction.facade/registry@1"
const RegistryV2Contract = "abstraction.facade/registry@2"

// RegistryService is a separately composed registry@1 and registry@2 host
// over the runtime's provider declarations, already listening on
// Options.RegistryEndpoint. The runtime serves it, publishes the profile and
// closes it with the runtime. Its rights action goes in Options.RightsActions.
type RegistryService interface {
	Serve(context.Context) error
	Close() error
}

func validateRegistry(options Options) error {
	if (options.Registry == nil) != (options.RegistryEndpoint == "") {
		return errors.New("runtime: a registry requires an explicit service and its endpoint")
	}
	return nil
}

func (h *Host) addRegistryCandidate(options Options) {
	h.registryIndex = -1
	if options.Registry == nil {
		return
	}
	h.registry = options.Registry
	h.registryIndex = len(h.candidates)
	contracts := []string{RegistryContract, RegistryV2Contract}
	if composed, ok := options.Registry.(interface{ RegistryContracts() []string }); ok {
		registryV3 := (&registration.RegistryV3Dispatcher{}).ServiceContract()
		for _, contract := range composed.RegistryContracts() {
			if (contract == registryV3 || contract == "abstraction.facade/machines@1") && !slices.Contains(contracts, contract) {
				contracts = append(contracts, contract)
			}
		}
	}
	for _, contract := range contracts {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: true, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.facade", Contract: contract,
			Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.RegistryEndpoint, Guarantees: []string{},
		}})
	}
}
