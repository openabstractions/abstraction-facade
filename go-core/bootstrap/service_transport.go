package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
)

// ErrServerProgramMissing reports a message endpoint (XPC) named without the
// runtime program that serves it. Such an endpoint answers only a client that
// names its server.
var ErrServerProgramMissing = errors.New("bootstrap: the endpoint answers only a client that names the runtime program serving it, and no runtime program was named")

// ServiceTransport is the client transport for one runtime service, for an
// app that calls a runtime service directly instead of resolving it through
// client.Discover. An empty endpoint selects the installed runtime's service,
// and on a message endpoint (XPC) the installed runtime as SelectInstalled
// proves it is the expected server. An explicit message endpoint expects
// program under this account; without program it is ErrServerProgramMissing.
// Every other endpoint is returned as given, and its transport proves the
// server as it always has.
func ServiceTransport(ctx context.Context, endpoint, program, service string) (listen.FrameClient, error) {
	if endpoint == "" {
		installed, err := InstalledEndpoint(service)
		if err != nil {
			return listen.FrameClient{}, err
		}
		if !listen.MessageEndpoint(installed) {
			return listen.FrameClient{Endpoint: installed}, nil
		}
		selection, err := SelectInstalled(ctx)
		if err != nil {
			return listen.FrameClient{}, fmt.Errorf("bootstrap: the installed runtime serving %s: %w", installed, err)
		}
		server := selection.Server
		return listen.FrameClient{Endpoint: installed, Server: &server}, nil
	}
	if !listen.MessageEndpoint(endpoint) {
		return listen.FrameClient{Endpoint: endpoint}, nil
	}
	if program != "" {
		if !filepath.IsAbs(program) {
			return listen.FrameClient{}, ErrDevelopmentProgram
		}
		who, err := identity.Self()
		if err != nil {
			return listen.FrameClient{}, err
		}
		expected := listen.ServerExpectation{Principal: who, Program: identity.CanonicalProgramPath(filepath.Clean(program))}
		return listen.FrameClient{Endpoint: endpoint, Server: &expected}, nil
	}
	return listen.FrameClient{}, fmt.Errorf("%w: %s", ErrServerProgramMissing, endpoint)
}
