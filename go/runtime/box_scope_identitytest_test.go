//go:build oa_identitytest

package runtime

import (
	"os"
	"path/filepath"
	"testing"

	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/identitytest"
	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"
)

// TestBoxedJobOwnersNeverShareTheImagesScope: one image outside every box
// keeps its exact job scope; two boxes of one app running it own two other
// scopes, and each binding names its box as both program and observation
// (identity ID-O1).
func TestBoxedJobOwnersNeverShareTheImagesScope(t *testing.T) {
	image := filepath.Join(t.TempDir(), "node.exe")
	if err := os.WriteFile(image, []byte("inert"), 0o600); err != nil {
		t.Fatal(err)
	}
	user := func(box string) identity.User {
		u := identity.User{Kind: "windows", SID: "owner"}
		if box != "" {
			u.Container = identity.Container{Kind: "appcontainer", ID: "S-1-15-2-1-2-3-4-5-6-7", Box: box}
		}
		return u
	}
	peers := identitytest.New(t, identitytest.Facts{User: user(""), Path: image},
		identitytest.Facts{User: user("node-app/0123456789abcdef"), Path: image},
		identitytest.Facts{User: user("node-app/fedcba9876543210"), Path: image})
	h := &jobHost{owner: "owner"}
	want, err := OwnerProgramScope("windows", "owner", image)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i, peer := range peers {
		scope, err := h.authorize(peer)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && scope != want {
			t.Fatalf("the unboxed job scope changed: %s", scope)
		}
		if seen[scope] {
			t.Fatalf("caller %d shares a job scope", i)
		}
		seen[scope] = true
		binding, err := h.authorizeBinding(peer)
		if err != nil {
			t.Fatal(err)
		}
		s := binding.Subject
		if i > 0 && (s.Program != "box:node-app/"+[]string{"", "0123456789abcdef", "fedcba9876543210"}[i] || s.Executable != s.Program) {
			t.Fatalf("box %d binding %+v", i, s)
		}
		if i == 0 && (s.Executable != filepath.Clean(image)) {
			t.Fatalf("the unboxed binding changed: %+v", s)
		}
		if got, err := acceptanceprovider.LocalSubjectScope(s.AccountKind, s.Account, s.Executable); err != nil || got != binding.Scope {
			t.Fatalf("caller %d binding scope %s, observation scope %s (%v)", i, binding.Scope, got, err)
		}
	}
}
