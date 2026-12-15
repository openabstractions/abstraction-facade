package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"github.com/openabstractions/abstraction-identity/listen"
	"os"
	"testing"
	"time"
)

// allowInstalledRuntimeInTests is an invocation-scoped opt-in for live journey
// tests. Only the exact value "1" permits installed-runtime selection.
const allowInstalledRuntimeInTests = "OA_TEST_ALLOW_INSTALLED_RUNTIME"

func installedEndpointTestPermission() error {
	return installedRuntimeTestPermission(testing.Testing(), os.Getenv(allowInstalledRuntimeInTests))
}

func installedRuntimeTestPermission(testBinary bool, optIn string) error {
	if testBinary && optIn != "1" {
		return fmt.Errorf("%w: test binaries require %s=1", ErrNoTrustedInstallation, allowInstalledRuntimeInTests)
	}
	return nil
}

var ErrNoTrustedInstallation = errors.New("bootstrap: no trusted runtime installation")

// ErrNotInstalled is selection's answer when it completed and found no
// installed runtime: no product on Windows, no user unit on Linux, no
// installed executable on macOS. A failed or refused read is never this
// answer. It wraps ErrNoTrustedInstallation.
var ErrNotInstalled = fmt.Errorf("%w: no runtime is installed", ErrNoTrustedInstallation)
var ErrAmbiguousInstallation = errors.New("bootstrap: multiple runtime installations require explicit selection")
var ErrUnsupportedSelection = errors.New("bootstrap: trusted installation selection is not implemented on this platform")

// Selection holds OS installation evidence independently of resolver replies.
// Server identifies the installed runtime process; it does not authenticate a
// different provider returned by that runtime. Keep selections immutable.
// SelectDevelopment returns a Selection without installation evidence: the
// caller's explicit development runtime, for client.NewVerified only.
type Selection struct {
	Endpoint string
	// EndpointFromEnvironment is true when ABSTRACTION_RUNTIME_ENDPOINT named
	// Endpoint, instead of this installation's own registration. That name is
	// the client's explicit choice: activation must report its absence as it
	// is, never start the installation and wait on it.
	EndpointFromEnvironment bool
	Server                  listen.ServerExpectation
}

// SelectInstalled reads the current user's registered runtime installation.
// No installation, activation or provider I/O is performed. A missing caller
// deadline receives a two-second budget. Native metadata queries are synchronous;
// cancellation is checked around each query, without claiming interruption of
// an in-progress OS metadata call.
func SelectInstalled(ctx context.Context) (Selection, error) {
	return selectInstalledForCaller(ctx, testing.Testing(), os.Getenv(allowInstalledRuntimeInTests), selectInstalled)
}

func selectInstalledForCaller(ctx context.Context, testBinary bool, optIn string, selectRuntime func(context.Context) (Selection, error)) (Selection, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Selection{}, err
	}
	if err := installedRuntimeTestPermission(testBinary, optIn); err != nil {
		return Selection{}, err
	}
	result, err := selectRuntime(ctx)
	if ctx.Err() != nil {
		return Selection{}, ctx.Err()
	}
	if err != nil {
		return Selection{}, fmt.Errorf("select installed runtime: %w", err)
	}
	return result, nil
}
