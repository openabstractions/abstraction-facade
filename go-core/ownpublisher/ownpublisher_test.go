package ownpublisher

import (
	"testing"

	identity "github.com/openabstractions/abstraction-identity"
)

// OA's release signature and a development key listed for OA's publisher
// are OA's; another signer, a key listed for another publisher, an
// untrusted or catalogue signature and an unsigned image are not.
func TestSignedIsDecidedByTheCertificate(t *testing.T) {
	release := identity.Code{Trusted: true, Organization: windowsSigner.organization, CommonName: windowsSigner.commonName, Country: windowsSigner.country}
	cases := []struct {
		name string
		ev   identity.ImageEvidence
		want bool
	}{
		{"release", identity.ImageEvidence{Code: release, Proof: identity.ProofBound}, true},
		{"release in a catalogue", identity.ImageEvidence{Code: withCatalog(release), Proof: identity.ProofBound}, false},
		{"untrusted chain", identity.ImageEvidence{Code: untrusted(release), Proof: identity.ProofBound}, false},
		{"another signer", identity.ImageEvidence{Code: identity.Code{Trusted: true, Organization: "Other", CommonName: "Other", Country: "LV"}, Proof: identity.ProofBound}, false},
		{"unsigned", identity.ImageEvidence{Proof: identity.ProofUnsigned}, false},
	}
	for _, c := range cases {
		if got := Signed(c.ev); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func withCatalog(c identity.Code) identity.Code { c.Catalog = true; return c }
func untrusted(c identity.Code) identity.Code   { c.Trusted = false; return c }
