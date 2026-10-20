package bootstrap

import (
	"errors"
	"os"
	"path/filepath"

	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
)

// RuntimeEndpointVariable names the environment variable that selects a
// runtime endpoint explicitly; a launcher sets it for a child it starts.
const RuntimeEndpointVariable = "ABSTRACTION_RUNTIME_ENDPOINT"

// ErrNoDevelopmentRuntime reports that neither the caller nor
// ABSTRACTION_RUNTIME_ENDPOINT named a development runtime.
var ErrNoDevelopmentRuntime = errors.New("bootstrap: no development runtime named; pass an endpoint or set ABSTRACTION_RUNTIME_ENDPOINT")

// ErrDevelopmentProgram reports a development runtime program that is not an
// absolute path.
var ErrDevelopmentProgram = errors.New("bootstrap: development runtime program must be an absolute path")

// DevelopmentEndpoint is the development runtime's endpoint [FAC-B5]: the
// explicit endpoint when the caller passes one, else ABSTRACTION_RUNTIME_ENDPOINT.
// The bool is true when a non-empty variable supplied it; with neither, the
// endpoint is empty and the bool false. It never reads the installation's
// registration.
func DevelopmentEndpoint(explicit string) (string, bool) {
	if explicit != "" {
		return explicit, false
	}
	endpoint := os.Getenv(RuntimeEndpointVariable)
	return endpoint, endpoint != ""
}

// SelectDevelopment pairs a development runtime's endpoint with its
// executable, served by the current account [FAC-B5]. The endpoint follows
// DevelopmentEndpoint. The Server expectation names identity.Self() and the
// canonical program path, so the client binds only that program run by this
// account. It contacts no runtime, reads no installation registration and
// starts no runtime.
//
// The returned Selection is the caller's explicit choice of runtime, whether
// the endpoint came from the argument or the variable. Pass it to
// client.NewVerified. It carries no installation evidence: never pass it to
// ActivateInstalled, and read its EndpointFromEnvironment only as where the
// endpoint name came from.
func SelectDevelopment(explicit, program string) (Selection, error) {
	endpoint, fromEnvironment := DevelopmentEndpoint(explicit)
	if endpoint == "" {
		return Selection{}, ErrNoDevelopmentRuntime
	}
	if !filepath.IsAbs(program) {
		return Selection{}, ErrDevelopmentProgram
	}
	who, err := identity.Self()
	if err != nil {
		return Selection{}, err
	}
	return Selection{
		Endpoint:                endpoint,
		EndpointFromEnvironment: fromEnvironment,
		Server:                  listen.ServerExpectation{Principal: who, Program: identity.CanonicalProgramPath(filepath.Clean(program))},
	}, nil
}
