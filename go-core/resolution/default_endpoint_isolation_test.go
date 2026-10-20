package resolution

import (
	"errors"
	"testing"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
)

func TestDefaultEndpointRefusesAmbientTestName(t *testing.T) {
	t.Setenv("OA_TEST_ALLOW_INSTALLED_RUNTIME", "")
	t.Setenv(bootstrap.RuntimeEndpointVariable, "")
	if endpoint, err := CheckedDefaultEndpoint(); endpoint != "" || !errors.Is(err, bootstrap.ErrNoTrustedInstallation) {
		t.Fatalf("ambient endpoint: %q %v", endpoint, err)
	}
	t.Setenv(bootstrap.RuntimeEndpointVariable, "fixture-owned-runtime")
	if endpoint, err := CheckedDefaultEndpoint(); err != nil || endpoint != "fixture-owned-runtime" {
		t.Fatalf("explicit endpoint: %q %v", endpoint, err)
	}
}
