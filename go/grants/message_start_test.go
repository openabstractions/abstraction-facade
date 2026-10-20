package grants

import (
	asks "github.com/openabstractions/abstraction-asks/go"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
	"strings"
	"testing"
)

func TestMessageStartRequiresExactNativeRecipeResource(t *testing.T) {
	resource := "app:receiver/start:" + strings.Repeat("a", 64)
	if FirstUseMode(ApplicationMessageStartAction, resource) != wire.PermissionFirstUseExact || FirstUseTier(ApplicationMessageStartAction, resource, TierFacts{}) != asks.TierSensitive {
		t.Fatal("startup consent tier")
	}
	verb, object, ok := FirstUseWords(ApplicationMessageStartAction, resource)
	if !ok {
		t.Fatal("startup disclosure")
	}
	// VISION 2026-10-31: the question says the receiver works with its
	// conversations' own access.
	// It names both the tools and access and reading any conversation.
	if got := verb + " " + object; got != "give “receiver” tasks in your “receiver” chats" {
		t.Fatal(got)
	}
	// Shown with the registered display name, filled in at popup time.
	if verb, object := MessageStartWords("Codex"); verb+" "+object != "give Codex tasks in your Codex chats" {
		t.Fatal(verb, object)
	}
	if got := MessageStartBody("Codex"); got != "Codex works on them with its own access, also while you're away." {
		t.Fatal(got)
	}
	if got := MessageStartDetails("Codex"); !strings.Contains(got, "read any Codex conversation") || !strings.Contains(got, "this direction only") || !strings.Contains(got, "Only you can allow it.") {
		t.Fatal(got)
	}
	if verb, object := MessageStartPreviousWords("Codex"); verb+" "+object != "ask Codex to read any of your Codex conversations and work in them with the tools and access they have, also while you are away; only you can allow this direction" {
		t.Fatal(verb, object)
	}
	if d, found := PermissionDefinition(ApplicationMessageStartAction); !found || !strings.Contains(d.Disclosure, "read any of your conversations with it and work in them with the tools and access they have") {
		t.Fatal("catalogue disclosure", d.Disclosure)
	}
	for _, bad := range []string{"app:receiver", "app:*", "account", resource + "x", "peer:" + resource} {
		if FirstUseMode(ApplicationMessageStartAction, bad) != wire.PermissionFirstUseNone {
			t.Fatal(bad)
		}
	}
}
