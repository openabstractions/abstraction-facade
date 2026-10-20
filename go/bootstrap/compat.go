// Package bootstrap preserves the original imports through the pure core.
package bootstrap

import (
	"context"
	core "github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
)

func Endpoint(service string) (string, error) { return core.Endpoint(service) }
func InstalledEndpoint(service string) (string, error) {
	return core.InstalledEndpoint(service)
}
func IsolatedXPCEndpoint(name, service string) (string, error) {
	return core.IsolatedXPCEndpoint(name, service)
}

type Selection = core.Selection

func SelectInstalled(ctx context.Context) (Selection, error) { return core.SelectInstalled(ctx) }

func ObserveInstalled(ctx context.Context) wire.BootstrapObservation {
	return core.ObserveInstalled(ctx)
}

// RuntimeEndpointVariable names the variable that selects a runtime endpoint.
const RuntimeEndpointVariable = core.RuntimeEndpointVariable

var ErrNoDevelopmentRuntime = core.ErrNoDevelopmentRuntime
var ErrDevelopmentProgram = core.ErrDevelopmentProgram

// DevelopmentEndpoint is the explicit endpoint, else the variable's [FAC-B5].
func DevelopmentEndpoint(explicit string) (string, bool) { return core.DevelopmentEndpoint(explicit) }

// SelectDevelopment pairs a development runtime with its program [FAC-B5].
func SelectDevelopment(explicit, program string) (Selection, error) {
	return core.SelectDevelopment(explicit, program)
}

// ProfileView is how this process sees the account's profile folders.
type ProfileView = core.ProfileView

// CurrentProfileView probes this process's profile view once.
func CurrentProfileView() (ProfileView, error) { return core.CurrentProfileView() }
