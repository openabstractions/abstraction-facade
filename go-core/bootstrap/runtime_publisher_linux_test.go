//go:build oa_identitytest && linux

package bootstrap

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"os"
	"path/filepath"
	"testing"

	"github.com/openabstractions/abstraction-facade/go-core/ownpublisher"
	identity "github.com/openabstractions/abstraction-identity"
)

// A client that imports only the facade reads a runtime with OA's detached
// release signature as OA's own.
func TestFacadeClientKnowsLinuxReleaseSignature(t *testing.T) {
	release := ownpublisher.WindowsRelease()
	ca := identity.IdentityTestNewSigner(t, pkix.Name{CommonName: "OA Test Release CA"}, nil, true)
	signer := identity.IdentityTestNewSigner(t, pkix.Name{CommonName: release.CommonName, Organization: []string{release.Organization},
		Country: []string{release.Country}}, &ca, false)
	saved := releaseAnchor
	releaseAnchor = func() ([]*x509.Certificate, []byte) { return []*x509.Certificate{ca.Cert}, signer.Cert.RawSubject }
	t.Cleanup(func() { releaseAnchor = saved; setRuntimePublisher() })
	identity.SetReleaseSigner(nil, nil)
	setRuntimePublisher()

	content := []byte("\x7fELF release runtime")
	program := filepath.Join(t.TempDir(), "openabstractions")
	if err := os.WriteFile(program, content, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program+identity.DetachedSignatureSuffix, signer.Sign(t, content), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(program)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	code, proof, _ := identity.DetachedCode(f, program)
	if err := identity.RuntimeImageAdmits(code, proof, nil, identity.RuntimeImageRule{Own: ownpublisher.Signed}); err != nil {
		t.Fatalf("a release-signed runtime was refused: %v", err)
	}
}
