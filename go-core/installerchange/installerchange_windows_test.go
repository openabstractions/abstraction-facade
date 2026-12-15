package installerchange

import (
	"errors"
	"testing"
)

// Msiexec and InstallProduct in a test program start nothing without a
// stand-in.
func TestATestProgramStartsNoInstaller(t *testing.T) {
	if err := Msiexec(t.Context(), Change{Kind: "remove", Arguments: []string{"/x", "{00000000-0000-0000-0000-000000000000}", "/qn"}}); !errors.Is(err, ErrUnderTest) {
		t.Fatalf("msiexec: %v", err)
	}
	if code, err := InstallProduct(Change{Kind: "install", Package: `C:\absent\package.msi`}, "REINSTALL=ALL"); code != 0 || !errors.Is(err, ErrUnderTest) {
		t.Fatalf("install product: %d %v", code, err)
	}
}
