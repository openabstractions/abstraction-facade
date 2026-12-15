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

// A build without an Apple team counts no macOS program as OA's; the team
// the signed build sets admits that team's anchored signature only.
func TestAppleTeamComesFromTheBuild(t *testing.T) {
	saved := appleTeam
	t.Cleanup(func() { appleTeam = saved })
	signed := identity.ImageEvidence{Code: identity.Code{Trusted: true, TeamID: "TEAM000001", TeamAnchored: true}, Proof: identity.ProofBound}
	appleTeam = ""
	if Signed(signed) {
		t.Fatal("a build without an Apple team accepted a macOS signature")
	}
	appleTeam = "TEAM000001"
	if !Signed(signed) {
		t.Fatal("the build's Apple team did not admit its own signature")
	}
	other := signed
	other.Code.TeamID = "TEAM000002"
	if Signed(other) {
		t.Fatal("another team counted as OA's")
	}
}
