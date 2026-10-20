// Package client supplies service bindings selected by the runtime resolver.
// Service absence is reported by the requested capability. Discovery performs
// no provider initialization. On Windows, default discovery that finds an
// installation whose runtime endpoint is absent starts that installation's
// runtime once (see bootstrap.ActivateInstalled); with no installation,
// resolution fails with runtime_unavailable.
package client

import (
	"context"
	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	"github.com/openabstractions/abstraction-identity/listen"
)

type Machine struct {
	endpoint      string
	server        *listen.ServerExpectation
	unverified    bool
	providerTrust resolution.ProviderTrust
	// Private seam for isolated installation-selection fixtures.
	selectInstalled func(context.Context) (bootstrap.Selection, error)
	// Private seam for isolated activation fixtures.
	activate func(context.Context, bootstrap.Selection) error
	// started remembers a failed start of the installed runtime for every
	// resolver of this Machine and its copies (activation.go).
	started *startMemory
}

// Discover selects registered installation evidence before contacting the resolver.
// Unsupported installation proof is returned explicitly. No unverified fallback.
// Resolve* methods query actual registrations and preserve typed refusals.
func Discover() *Machine { return &Machine{started: &startMemory{}} }
