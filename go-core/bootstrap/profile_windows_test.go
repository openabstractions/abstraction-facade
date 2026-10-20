package bootstrap

import (
	"github.com/openabstractions/abstraction-identity/go/profile"
	"testing"
)

func TestProfileCompatibilitySharesIdentityCache(t *testing.T) {
	var _ profile.View = ProfileView{}
	first, err := CurrentProfileView()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCALAPPDATA", "relative-second-probe-must-not-run")
	shared, sharedErr := profile.Current()
	again, againErr := CurrentProfileView()
	if sharedErr != nil || againErr != nil || shared != first || again != first {
		t.Fatalf("profile forwarding changed cache: %v %v %v %v %v", first, shared, again, sharedErr, againErr)
	}
}
