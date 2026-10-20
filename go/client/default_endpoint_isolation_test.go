package client

import (
	"context"
	"errors"
	"testing"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
)

func TestDefaultClientsRefuseInstalledRuntimeWithoutSeams(t *testing.T) {
	t.Setenv("OA_TEST_ALLOW_INSTALLED_RUNTIME", "")
	t.Setenv(bootstrap.RuntimeEndpointVariable, "")
	for _, machine := range []*Machine{New(""), NewUnverified(""), Discover()} {
		if _, err := machine.ResolveLoggingSink(context.Background(), Requirements{}); !errors.Is(err, bootstrap.ErrNoTrustedInstallation) {
			t.Fatalf("ambient resolution: %v", err)
		}
	}
}
