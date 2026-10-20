package bootstrap

import (
	"errors"
	"testing"
)

func TestServiceNames(t *testing.T) {
	for _, name := range []string{"", `../runtime`, "with space", `other\pipe`} {
		if _, err := EndpointNameFingerprintForTest(name, false); err == nil {
			t.Fatalf("invalid service accepted: %q", name)
		}
	}
}

func TestDefaultEndpointNamesRefuseTestBinary(t *testing.T) {
	t.Setenv(allowInstalledRuntimeInTests, "")
	for _, endpoint := range []func(string) (string, error){Endpoint, InstalledEndpoint} {
		if name, err := endpoint("runtime-v1"); name != "" || !errors.Is(err, ErrNoTrustedInstallation) {
			t.Fatalf("default endpoint escaped refusal: %q %v", name, err)
		}
	}
}
