package bootstrap

import (
	"crypto/sha256"
	"testing"
)

func TestInstalledDarwinEndpointsAreFixed(t *testing.T) {
	for _, service := range []string{"resource-table-v1", "lend-v1"} {
		if _, ok := installedXPCServices[service]; !ok {
			t.Fatalf("runtime service %q is absent from the installed XPC roster", service)
		}
	}
	for service := range installedXPCServices {
		got, err := EndpointNameFingerprintForTest(service, true)
		if err != nil || got != sha256.Sum256([]byte("xpc:"+installedXPCPrefix+service)) {
			t.Fatalf("InstalledEndpoint(%q) = %q, %v", service, got, err)
		}
	}
	for _, service := range []string{"", "future-v1", "../runtime"} {
		if _, err := EndpointNameFingerprintForTest(service, true); err == nil {
			t.Fatalf("unpublished service accepted: %q", service)
		}
	}
	ordinary, err := EndpointNameFingerprintForTest("runtime-v1", false)
	if err != nil || ordinary == sha256.Sum256([]byte("xpc:"+installedXPCPrefix+"runtime-v1")) {
		t.Fatalf("generic endpoint changed: %q, %v", ordinary, err)
	}
}
