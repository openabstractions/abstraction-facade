//go:build oa_identitytest

package ownpublisher

import (
	"strings"
	"testing"

	identity "github.com/openabstractions/abstraction-identity"
)

// A development key is OA's only while the machine's trust list holds it
// for OA's development publisher: a key listed for another publisher, and
// OA's key once it leaves the list, are not.
func TestDevKeyIsOAsOnlyForOAsPublisher(t *testing.T) {
	ours, theirs := strings.Repeat("a", 64), strings.Repeat("b", 64)
	set := identity.IdentityTestDevTrust(t, []identity.DevKey{{KeyID: ours, Publisher: DevPublisher}, {KeyID: theirs, Publisher: "another-vendor"}})
	dev := func(key, publisher string) identity.ImageEvidence {
		return identity.ImageEvidence{Proof: identity.ProofBound, Code: identity.Code{Trusted: true, DevKeyID: key, DevPublisher: publisher, Product: "Helper"}}
	}
	if !Signed(dev(ours, DevPublisher)) {
		t.Fatal("a key listed for OA's publisher is not OA's")
	}
	if Signed(dev(theirs, "another-vendor")) {
		t.Fatal("a key listed for another publisher reads as OA's")
	}
	if Signed(dev(theirs, DevPublisher)) {
		t.Fatal("another publisher's key claiming OA's publisher reads as OA's")
	}
	set(nil)
	if Signed(dev(ours, DevPublisher)) {
		t.Fatal("a key off the list is still OA's")
	}
}
