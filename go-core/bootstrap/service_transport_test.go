package bootstrap

import (
	"context"
	"errors"
	"os"
	"testing"

	identity "github.com/openabstractions/abstraction-identity"
)

func TestServiceTransportNamesTheServerOfAMessageEndpoint(t *testing.T) {
	ctx := context.Background()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	plain := "fixture-endpoint"
	got, err := ServiceTransport(ctx, plain, program, "resource-table-v1")
	if err != nil || got.Endpoint != plain || got.Server != nil {
		t.Fatalf("a path endpoint changed: %+v, %v", got, err)
	}
	xpc := "xpc:org.openabstractions.fixture.resource-table-v1"
	if _, err := ServiceTransport(ctx, xpc, "", "resource-table-v1"); !errors.Is(err, ErrServerProgramMissing) {
		t.Fatalf("an XPC endpoint without its program: %v", err)
	}
	if _, err := ServiceTransport(ctx, xpc, "relative", "resource-table-v1"); !errors.Is(err, ErrDevelopmentProgram) {
		t.Fatalf("a relative program: %v", err)
	}
	got, err = ServiceTransport(ctx, xpc, program, "resource-table-v1")
	if err != nil || got.Server == nil {
		t.Fatalf("an XPC endpoint with its program: %+v, %v", got, err)
	}
	who, err := identity.Self()
	if err != nil {
		t.Fatal(err)
	}
	if got.Server.Program != identity.CanonicalProgramPath(program) || got.Server.Principal != who {
		t.Fatalf("expected server %+v, want %s under %+v", *got.Server, program, who)
	}
}
