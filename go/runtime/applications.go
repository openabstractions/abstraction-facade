package runtime

import (
	"context"
	"errors"

	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
)

// ApplicationsContract is the provider applications profile a applications service publishes.
const ApplicationsContract = "abstraction.facade/applications@2"

// ApplicationsService is a separately composed abstraction.facade/applications@2 host
// over the runtime's application directory, already listening on
// Options.ApplicationsEndpoint. The runtime serves it, publishes the profile and
// closes it with the runtime. Its rights action goes in Options.RightsActions.
type ApplicationsService interface {
	Serve(context.Context) error
	Close() error
}

func validateApplications(options Options) error {
	if (options.Applications == nil) != (options.ApplicationsEndpoint == "") {
		return errors.New("runtime: a applications requires an explicit service and its endpoint")
	}
	return nil
}

func (h *Host) addApplicationsCandidate(options Options) {
	h.applicationsIndex = -1
	h.applicationsV3Index = -1
	h.messagesIndex = -1
	if options.Applications == nil {
		return
	}
	h.applications = options.Applications
	// A service that reads not ready publishes its contracts not ready: a
	// resolution answers not_ready until the runtime starts again.
	ready := true
	if held, ok := options.Applications.(interface{ ApplicationsReady() bool }); ok {
		ready = held.ApplicationsReady()
	}
	h.applicationsIndex = len(h.candidates)
	h.candidates = append(h.candidates, resolverhost.Candidate{Ready: ready, Reference: wire.ServiceReference{
		Provider: "openabstractions.user-runtime", Capability: "abstraction.facade", Contract: ApplicationsContract,
		Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.ApplicationsEndpoint, Guarantees: []string{},
	}})
	// Optional composition capability. The required ApplicationsService stays
	// unchanged; only an installed native handler may offer this exact family.
	if native, ok := options.Applications.(interface{ ApplicationContracts() []string }); ok {
		for _, contract := range native.ApplicationContracts() {
			if contract == "abstraction.facade/applications@3" || contract == "abstraction.facade/messages@1" {
				if contract == "abstraction.facade/applications@3" {
					if h.applicationsV3Index >= 0 {
						continue
					}
					h.applicationsV3Index = len(h.candidates)
				} else {
					if h.messagesIndex >= 0 {
						continue
					}
					h.messagesIndex = len(h.candidates)
				}
				h.candidates = append(h.candidates, resolverhost.Candidate{Ready: ready, Reference: wire.ServiceReference{Provider: "openabstractions.user-runtime", Capability: "abstraction.facade", Contract: contract, Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.ApplicationsEndpoint, Guarantees: []string{}}})
			}
		}
	}
}
