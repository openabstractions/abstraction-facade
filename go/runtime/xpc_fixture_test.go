package runtime

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/openabstractions/abstraction-facade/go/client"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
)

// xpcFixtureServices maps a fixture's endpoint name to its runtime service.
var xpcFixtureServices = map[string]string{
	"runtime": "runtime-v1", "log": "logging-v1", "config": "config-v1", "job": "job-acceptance-v1",
	"selected-log": "logging-v1", "selected-config": "config-v1",
}

// xpcFixtureEndpoint names a fixture endpoint in the isolated XPC namespace
// xpctest.Main owns on macOS. ok is false elsewhere.
func xpcFixtureEndpoint(fixture string) (string, bool) {
	service, known := xpcFixtureServices[fixture]
	if !known {
		return "", false
	}
	return xpcEndpointFor(service)
}

// afUnixOnDarwin reports a macOS endpoint on AF_UNIX, where a caller is
// proven to pid at most (ruling 11).
func afUnixOnDarwin(endpoint string) bool {
	return runtime.GOOS == "darwin" && !strings.HasPrefix(endpoint, "xpc:")
}

// assertPIDRefusal checks that a Program right on macOS AF_UNIX is refused
// with the caller proven to pid at most.
func assertPIDRefusal(t *testing.T, err error) {
	t.Helper()
	var proof *identity.ProofError
	if !errors.As(err, &proof) || proof.Got > identity.ProofPID || proof.Want <= identity.ProofPID {
		t.Fatalf("want a refusal with the caller proven to pid at most, got %v", err)
	}
}

// fixtureServer is the server a fixture client expects at endpoint. Over XPC
// that is this test program running as this user; listeners and clients share
// the launchd job. Other transports name no server.
func fixtureServer(endpoint string) *listen.ServerExpectation {
	if !strings.HasPrefix(endpoint, "xpc:") {
		return nil
	}
	program, err := os.Executable()
	if err != nil {
		return nil
	}
	return &listen.ServerExpectation{Principal: identity.User{Kind: "posix", UID: os.Getuid(), GID: -1}, Program: program}
}

// fixtureMachine opens the resolver at endpoint. Over XPC the client checks
// that the server is this test program running as this user, which it is:
// listeners and clients share the launchd job.
func fixtureMachine(t *testing.T, endpoint string) *client.Machine {
	t.Helper()
	if !strings.HasPrefix(endpoint, "xpc:") {
		return client.New(endpoint)
	}
	server := fixtureServer(endpoint)
	if server == nil {
		t.Fatal("no executable path for the XPC server expectation")
	}
	return client.NewVerified(endpoint, *server)
}

// xpcFixtureSiblings maps the suffix a test appends to a fixture endpoint to
// the runtime service that endpoint stands for over XPC.
var xpcFixtureSiblings = map[string]string{
	"-inference": "inference-v1", "-model": "model-v1", "-router": "router-v1",
	"-rights": "rights-authorization-v1", "-storage": "storage-content-v1",
	"-asks": "asks-application-v1", "-apps": "applications-v1", "-selectors": "rights-authorization-v1",
}

// fixtureSibling derives a further endpoint from a fixture endpoint. Over XPC
// a suffix names its service, and "-replacement" names the base endpoint's
// service in the job's second namespace.
func fixtureSibling(t *testing.T, endpoint, suffix string) string {
	t.Helper()
	if !strings.HasPrefix(endpoint, "xpc:") {
		return endpoint + suffix
	}
	var sibling string
	var ok bool
	if suffix == "-replacement" {
		sibling, ok = xpcSecondEndpointFor(endpoint[strings.LastIndexByte(endpoint, '.')+1:])
	} else if service, known := xpcFixtureSiblings[suffix]; known {
		sibling, ok = xpcEndpointFor(service)
	}
	if !ok {
		t.Fatalf("no XPC fixture endpoint for %s%s", endpoint, suffix)
	}
	return sibling
}

// programProofUnavailable reports macOS without the job's XPC namespace,
// where no fixture caller can be proven to program level.
func programProofUnavailable() bool {
	_, xpc := xpcEndpointFor("runtime-v1")
	return runtime.GOOS == "darwin" && !xpc
}

// whyListenerLifecycle names the XPC difference that keeps a test off macOS:
// launchd keeps a closed listener's Mach name, so a caller of a stopped
// service waits for its deadline instead of failing at once, and a listener
// opened again in the same process is not reached.
const whyListenerLifecycle = "stops or restarts a listener in process; on macOS XPC a stopped service holds its callers until their deadline"

// skipOnMacOS skips a test on macOS for the reason given.
func skipOnMacOS(t *testing.T, why string) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		t.Skip(why)
	}
}
