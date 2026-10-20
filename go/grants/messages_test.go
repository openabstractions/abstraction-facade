package grants

import (
	"strings"
	"testing"

	asks "github.com/openabstractions/abstraction-asks/go"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

func TestMessageDirectionFirstUseIsPersonOnly(t *testing.T) {
	d, ok := PermissionDefinition(ApplicationMessageAction)
	if !ok || !d.Served || d.OwnerContract != "abstraction.facade/messages@1" || len(d.Operations) != 1 || d.Operations[0] != "abstraction.facade/messages@1#Send" {
		t.Fatal("message direction lacks its receiving definition", d)
	}
	for _, resource := range []string{"app:claude", "app:codex-1", "app:" + strings.Repeat("a", 64)} {
		if FirstUseMode(ApplicationMessageAction, resource) != wire.PermissionFirstUseExact || FirstUseTier(ApplicationMessageAction, resource, TierFacts{}) != asks.TierSensitive {
			t.Fatal("message direction escaped exact person-only consent", resource)
		}
		verb, object, ok := FirstUseWords(ApplicationMessageAction, resource)
		if !ok || verb != "send messages" || !strings.Contains(object, "which receives them as tasks in its own chat and can act on them, also while you are away") {
			t.Fatal("message consequence omitted", verb, object)
		}
	}
	for _, resource := range []string{"account", "apps", "app:*", "app:", "app:Upper", "app:_claude", "app:claude/other", "app:" + strings.Repeat("a", 65)} {
		if FirstUseMode(ApplicationMessageAction, resource) != wire.PermissionFirstUseNone {
			t.Fatal("broader or malformed message question admitted", resource)
		}
	}
	if Paired(ApplicationMessageAction, "app:claude") {
		// Exact message direction is not the content read/write paired profile.
		t.Fatal("message direction became a paired effect")
	}
	peer := "peer:" + strings.Repeat("a", 64) + "/app:claude"
	if FirstUseMode(ApplicationMessageAction, peer) != wire.PermissionFirstUseExact || FirstUseTier(ApplicationMessageAction, peer, TierFacts{}) != asks.TierSensitive {
		t.Fatal("paired destination lost exact person authority")
	}
	_, words, ok := FirstUseWords(ApplicationMessageAction, peer)
	if !ok || !strings.Contains(words, strings.Repeat("a", 64)) || !strings.Contains(words, "there, also while you are away") {
		t.Fatal(words)
	}
	for _, bad := range []string{"peer:" + strings.Repeat("A", 64) + "/app:claude", "peer:" + strings.Repeat("a", 64) + "/app:*", "peer:" + strings.Repeat("a", 64) + "/app:claude/else"} {
		if FirstUseMode(ApplicationMessageAction, bad) != wire.PermissionFirstUseNone {
			t.Fatal(bad)
		}
	}
}
