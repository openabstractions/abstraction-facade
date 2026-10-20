package bootstrap

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	identity "github.com/openabstractions/abstraction-identity"
)

func TestSelectDevelopment(t *testing.T) {
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ABSTRACTION_RUNTIME_ENDPOINT", "")
	if endpoint, fromEnvironment := DevelopmentEndpoint(""); endpoint != "" || fromEnvironment {
		t.Fatalf("empty variable supplied an endpoint: %q %v", endpoint, fromEnvironment)
	}
	if _, err := SelectDevelopment("", program); !errors.Is(err, ErrNoDevelopmentRuntime) {
		t.Fatalf("no endpoint: %v", err)
	}
	if _, err := SelectDevelopment("explicit", "relative"); !errors.Is(err, ErrDevelopmentProgram) {
		t.Fatalf("relative program: %v", err)
	}
	t.Setenv("ABSTRACTION_RUNTIME_ENDPOINT", "from-environment")
	got, err := SelectDevelopment("", program)
	if err != nil || got.Endpoint != "from-environment" || !got.EndpointFromEnvironment {
		t.Fatalf("environment: %+v %v", got, err)
	}
	who, err := identity.Self()
	if err != nil {
		t.Fatal(err)
	}
	if got.Server.Principal.SID != who.SID || got.Server.Principal.UID != who.UID || got.Server.Program != identity.CanonicalProgramPath(filepath.Clean(program)) {
		t.Fatalf("server: %+v", got.Server)
	}
	got, err = SelectDevelopment("explicit", program)
	if err != nil || got.Endpoint != "explicit" || got.EndpointFromEnvironment {
		t.Fatalf("explicit override: %+v %v", got, err)
	}
}
