package resolution

import (
	"context"
	"errors"
	"fmt"
	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	wire "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"
	identity "github.com/openabstractions/abstraction-identity"
)

// endpointSeq numbers fixture endpoints within this process.
var endpointSeq atomic.Int64

func unusedEndpoint(t *testing.T, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\oa-%s-%d-%d`, name, os.Getpid(), endpointSeq.Add(1))
	}
	dir, err := os.MkdirTemp("", "oa-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, name+".sock")
}

func resolutionError(t *testing.T, err error, status ErrorStatus, lookedFor string) *Error {
	t.Helper()
	var refused *Error
	if !errors.As(err, &refused) {
		t.Fatalf("want *Error %s, got %T: %v", status, err, err)
	}
	if refused.Status != status || refused.Capability != "abstraction.logging" || refused.Contract != "abstraction.logging/sink@1" || refused.LookedFor != lookedFor {
		t.Fatalf("got %+v, want %s at %q", refused, status, lookedFor)
	}
	return refused
}

// An adopted capability with no runtime fails with the facade's resolution
// error, visibly, and the application substitutes nothing. ResolveService
// returns no binding, only the error.
func TestNoRuntimeInstalledIsAResolutionError(t *testing.T) {
	absent := errors.New("select installed runtime: no trusted runtime installation")
	m := Discover()
	m.selectInstalled = func(context.Context) (bootstrap.Selection, error) { return bootstrap.Selection{}, absent }
	sink, err := m.ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{})
	if sink.Transport().Endpoint != "" {
		t.Fatalf("ResolveLog returned a client with no runtime: %v", sink)
	}
	refused := resolutionError(t, err, RuntimeUnavailable, "the installed runtime")
	if !errors.Is(err, absent) || refused.Unwrap() != absent {
		t.Fatalf("selection failure is not the cause: %v", err)
	}
	if _, ok := refused.Refusal(); ok {
		t.Fatal("runtime_unavailable reported as a resolver refusal")
	}
	if got := err.Error(); got != "service resolution: runtime_unavailable: abstraction.logging/sink@1 (capability abstraction.logging) at the installed runtime: "+absent.Error()+
		". The OpenAbstractions runtime did not answer. Start it with `openabstractions start`, or install it if it is missing, then retry." {
		t.Fatalf("message %q", got)
	}
}

func TestUnsupportedPlatformNamesThePlatform(t *testing.T) {
	selection := fmt.Errorf("select installed runtime: %w", &bootstrap.UnsupportedPlatformError{Platform: "android"})
	m := Discover()
	m.selectInstalled = func(context.Context) (bootstrap.Selection, error) { return bootstrap.Selection{}, selection }
	_, err := m.ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{})
	refused := resolutionError(t, err, RuntimeUnavailable, "the installed runtime")
	if refused.Platform != "android" || !errors.Is(err, bootstrap.ErrUnsupportedSelection) {
		t.Fatalf("platform or cause lost: %+v", refused)
	}
	if got := err.Error(); got != "service resolution: runtime_unavailable: abstraction.logging/sink@1 (capability abstraction.logging) at the installed runtime: no supported OpenAbstractions runtime exists for android" {
		t.Fatalf("message %q", got)
	}
}

func TestExplicitEndpointNobodyListensOnIsAResolutionError(t *testing.T) {
	endpoint := unusedEndpoint(t, "absent-resolver")
	_, err := NewUnverified(endpoint).ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{})
	refused := resolutionError(t, err, RuntimeUnavailable, "the explicit endpoint "+endpoint)
	var service *wire.ServiceError
	if refused.Err == nil || errors.As(err, &service) {
		t.Fatalf("transport failure lost or reported as a service error: %v", err)
	}
}

func TestRuntimeWithoutTheServiceIsTheResolversRefusal(t *testing.T) {
	endpoint := unusedEndpoint(t, "empty-resolver")
	catalog, err := resolverhost.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	h, err := resolverhost.Listen(endpoint, catalog, func(*identity.Peer, wire.ServiceReference) bool { return true })
	if runtime.GOOS == "darwin" {
		if h != nil {
			h.Close()
			t.Fatal("insufficiently proven caller created a resolver")
		}
		if !errors.Is(err, identity.ErrNotProven) {
			t.Fatalf("expected startup proof refusal, got %v", err)
		}
		for _, path := range []string{endpoint, endpoint + ".lock"} {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("proof refusal created endpoint artifact %q: %v", path, err)
			}
		}
		t.Skip("native Darwin sockets refuse Program at startup; resolver service refusal needs a running XPC host")
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	hostErrors := make(chan error, 4)
	h.OnError = func(err error) {
		select {
		case hostErrors <- err:
		default:
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	defer func() { cancel(); h.Close(); <-done }()

	_, err = NewUnverified(endpoint).ResolveService(ctx, "abstraction.logging/sink@1", Requirements{})
	refused := resolutionError(t, err, ErrorStatus(wire.ResolutionStatusUnavailable.String()), "the explicit endpoint "+endpoint)
	if status, ok := refused.Refusal(); !ok || status != wire.ResolutionStatusUnavailable || refused.Err != nil {
		t.Fatalf("resolver refusal %+v", refused)
	}

	// Success is unchanged: a registered local reference binds without a call.
	ref := wire.ServiceReference{Provider: "test", Capability: "abstraction.logging", Contract: "abstraction.logging/sink@1", Scope: wire.ScopeLocal, Transport: LocalTransport, Endpoint: unusedEndpoint(t, "sink")}
	if catalog, err = resolverhost.New([]resolverhost.Candidate{{Ready: true, Reference: ref}}); err != nil {
		t.Fatal(err)
	}
	if err = h.Update(catalog); err != nil {
		t.Fatal(err)
	}
	if client, err := NewUnverified(endpoint).ResolveService(ctx, "abstraction.logging/sink@1", Requirements{}); err != nil || client.Transport().Endpoint == "" {
		t.Fatalf("registered service: %v", err)
	}
}

// An endpoint ABSTRACTION_RUNTIME_ENDPOINT named is the client's explicit
// choice, like NewVerified/NewUnverified: SDK activation never starts the
// selected installation to wait on it, and its absence is reported at once.
func TestEnvironmentNamedEndpointIsNeverActivated(t *testing.T) {
	endpoint := unusedEndpoint(t, "environment-named")
	m := Discover()
	m.selectInstalled = func(context.Context) (bootstrap.Selection, error) {
		return bootstrap.Selection{Endpoint: endpoint, EndpointFromEnvironment: true}, nil
	}
	m.activate = func(context.Context, bootstrap.Selection) error {
		t.Fatal("environment-named endpoint activated")
		return nil
	}
	_, err := m.ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{})
	resolutionError(t, err, RuntimeUnavailable, "the installed runtime at "+endpoint)
}

func TestCallerCancellationStaysTheContextError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	m := Discover()
	m.selectInstalled = func(selection context.Context) (bootstrap.Selection, error) {
		cancel()
		<-selection.Done()
		return bootstrap.Selection{}, selection.Err()
	}
	_, err := m.ResolveService(ctx, "abstraction.logging/sink@1", Requirements{})
	var refused *Error
	if !errors.Is(err, context.Canceled) || errors.As(err, &refused) {
		t.Fatalf("caller cancellation became %v", err)
	}
}

// Polish 0.8.1: a resolution failure says in plain words what to do. The
// remedy names the capability and requested contract, because the resolver's
// refusal carries only its status.
func TestResolutionFailuresNameARemedy(t *testing.T) {
	m := Discover()
	m.selectInstalled = func(context.Context) (bootstrap.Selection, error) {
		return bootstrap.Selection{}, fmt.Errorf("select installed runtime: %w", bootstrap.ErrNoTrustedInstallation)
	}
	_, err := m.ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{})
	resolutionError(t, err, RuntimeUnavailable, "the installed runtime")
	if want := "OpenAbstractions is not installed for this user. Install it, then retry."; !strings.HasSuffix(err.Error(), ". "+want) {
		t.Fatalf("no-install remedy missing: %q", err)
	}
	m.selectInstalled = func(context.Context) (bootstrap.Selection, error) {
		return bootstrap.Selection{}, bootstrap.ErrAmbiguousInstallation
	}
	_, err = m.ResolveService(context.Background(), "abstraction.logging/sink@1", Requirements{})
	if !strings.Contains(err.Error(), "installed more than once on this computer. Remove one copy") {
		t.Fatalf("ambiguous-install remedy missing: %q", err)
	}

	if runtime.GOOS == "darwin" {
		t.Skip("native Darwin sockets refuse Program at startup; resolver refusals need a running XPC host")
	}
	endpoint := unusedEndpoint(t, "remedy-resolver")
	other := wire.ServiceReference{Provider: "test", Capability: "abstraction.logging", Contract: "abstraction.logging/sink@9", Scope: wire.ScopeLocal, Transport: LocalTransport, Endpoint: unusedEndpoint(t, "sink9")}
	catalog, err := resolverhost.New([]resolverhost.Candidate{{Ready: true, Reference: other}})
	if err != nil {
		t.Fatal(err)
	}
	permit := true
	h, err := resolverhost.Listen(endpoint, catalog, func(*identity.Peer, wire.ServiceReference) bool { return permit })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	defer func() { cancel(); h.Close(); <-done }()

	_, err = NewUnverified(endpoint).ResolveService(ctx, "abstraction.logging/sink@1", Requirements{})
	resolutionError(t, err, ErrorStatus(wire.ResolutionStatusIncompatible.String()), "the explicit endpoint "+endpoint)
	if want := "The runtime serves abstraction.logging in another version than abstraction.logging/sink@1. `openabstractions provider list` shows the versions it serves"; !strings.Contains(err.Error(), want) {
		t.Fatalf("incompatible remedy missing: %q", err)
	}

	permit = false
	_, err = NewUnverified(endpoint).ResolveService(ctx, "abstraction.logging/sink@1", Requirements{})
	resolutionError(t, err, ErrorStatus(wire.ResolutionStatusForbidden.String()), "the explicit endpoint "+endpoint)
	if want := "The runtime serves abstraction.logging only to programs of the user account it runs for"; !strings.Contains(err.Error(), want) {
		t.Fatalf("forbidden remedy missing: %q", err)
	}

	_, err = NewUnverified(unusedEndpoint(t, "remedy-absent")).ResolveService(ctx, "abstraction.logging/sink@1", Requirements{})
	if want := "No runtime answered at that endpoint."; !strings.Contains(err.Error(), want) {
		t.Fatalf("explicit-endpoint remedy missing: %q", err)
	}
}
