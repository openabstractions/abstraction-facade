package oatest

import (
	"errors"
	"os"
	goruntime "runtime"
	"testing"

	facade "github.com/openabstractions/abstraction-facade/go/client"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/testisolation/personfolders"
)

// TestMain keeps this package's per-user folders temporary.
func TestMain(m *testing.M) { os.Exit(personfolders.Main(m)) }

// An adopter's test reaches the started runtime through the published client:
// the registry answers discovery and resolves chat@2 on both placements.
func TestStartedRuntimeResolvesThroughThePublishedClient(t *testing.T) {
	cfg := NewConfig("resolve")
	cfg.JobRoot, cfg.Upstream = t.TempDir(), "http://127.0.0.1:1"
	host, err := Open(cfg)
	if host != nil {
		defer host.Stop(t)
	}
	if goruntime.GOOS == "darwin" {
		if host != nil || !errors.Is(err, identity.ErrNotProven) {
			t.Fatalf("Darwin Unix runtime must refuse Program proof: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := TestContext(t)
	defer cancel()
	machine := facade.NewUnverified(cfg.RuntimeEndpoint)
	for _, scope := range []facade.Scope{facade.ScopeLocal, facade.ScopeRemote} {
		if _, err := machine.ResolveInferenceChatV2(ctx, facade.Requirements{Scope: scope}); err != nil {
			t.Fatalf("chat@2 scope %v: %v", scope, err)
		}
	}
}

func TestEndpointsArePrivateAndDistinct(t *testing.T) {
	a, b := NewConfig("x"), NewConfig("x")
	if a.RuntimeEndpoint == b.RuntimeEndpoint || a.RuntimeEndpoint == a.LogEndpoint {
		t.Fatalf("endpoints repeat: %q %q %q", a.RuntimeEndpoint, b.RuntimeEndpoint, a.LogEndpoint)
	}
}
