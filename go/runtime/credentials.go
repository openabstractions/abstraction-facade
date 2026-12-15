package runtime

import (
	"context"
	"errors"

	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
)

// CredentialsService is a separately composed credentials host, for example
// abstraction-credentials/go/service.Host, already listening on
// Options.CredentialsEndpoint. The runtime serves it, publishes
// abstraction.credentials/holder@1 and manager@1 and, when an enforcer
// designation is configured, applier@1 and applier@3, and closes it with the
// runtime.
// Its decision function and rights actions (Options.RightsActions) belong to
// the composition.
type CredentialsService interface {
	Serve(context.Context) error
	Close() error
	ApplierAvailable() bool
}

// ScopedCredentialsService is optional. The composition advertises the new
// receiving profiles only when their actual shared authorization is configured.
type ScopedCredentialsService interface {
	ScopedAvailable() bool
	ScopedApplierAvailable() bool
}

// KeyWrapService is optional. The composition advertises wrap@1 only when it
// designates the program that may call it (credentials CRED-W1).
type KeyWrapService interface {
	KeyWrapAvailable() bool
}

func validateCredentials(options Options) error {
	if (options.Credentials == nil) != (options.CredentialsEndpoint == "") {
		return errors.New("runtime: credentials require an explicit service and its endpoint")
	}
	return nil
}

func (h *Host) addCredentialCandidates(options Options) {
	if options.Credentials == nil {
		return
	}
	h.credentials = options.Credentials
	h.credentialsIndex = len(h.candidates)
	// manager@1, applier@3 and reader@2 are served beside the versions they
	// replace until 0.10.0 (ruling 2026-11-24 item 32).
	contracts := []string{"abstraction.credentials/holder@1", "abstraction.credentials/manager@1"}
	if options.Credentials.ApplierAvailable() {
		contracts = append(contracts, "abstraction.credentials/applier@1", "abstraction.credentials/applier@3")
	}
	if scoped, ok := options.Credentials.(ScopedCredentialsService); ok && scoped.ScopedAvailable() {
		contracts = append(contracts, "abstraction.credentials/reader@1", "abstraction.credentials/reader@2", "abstraction.credentials/holder@2")
		if scoped.ScopedApplierAvailable() {
			contracts = append(contracts, "abstraction.credentials/applier@2")
		}
	}
	if wrap, ok := options.Credentials.(KeyWrapService); ok && wrap.KeyWrapAvailable() {
		contracts = append(contracts, "abstraction.credentials/wrap@1")
	}
	for _, contract := range contracts {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: true, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.credentials", Contract: contract, Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.CredentialsEndpoint, Guarantees: []string{},
		}})
	}
}
