// Package ownpublisher answers whether an image is OA's own. The answer
// comes only from the image's verified signature: OA's release signer, or a
// development key whose trust list entry names OA's development publisher.
// No name, folder or catalogue entry answers it.
package ownpublisher

import identity "github.com/openabstractions/abstraction-identity"

type authenticodeSubject struct {
	organization, commonName, country string
}

// Signed reports whether identity verified ev's image as signed by OA: by
// OA's release signer for its platform, or by a development key the
// machine's trust list holds for DevPublisher. An unsigned image, a
// tampered one and one signed by anyone else are not OA's.
func Signed(ev identity.ImageEvidence) bool {
	code, proof := ev.Code, ev.Proof
	if proof == identity.ProofUnsigned {
		return false
	}
	if code.DevPublisher != "" {
		_, listed := identity.PublisherOfCode(code, proof)
		return listed && code.DevPublisher == DevPublisher
	}
	if proof != identity.ProofBound || !code.Trusted || code.Catalog {
		return false
	}
	switch {
	case code.TeamID != "":
		return appleTeam != "" && code.TeamID == appleTeam && code.TeamAnchored
	case code.Organization != "":
		return code.Organization == windowsSigner.organization && code.CommonName == windowsSigner.commonName &&
			code.Country == windowsSigner.country
	}
	return false
}

// WindowsRelease is the Code identity reads from an image OA's release
// signer signed on Windows, with a chain Windows trusts.
func WindowsRelease() identity.Code {
	return identity.Code{Trusted: true, Organization: windowsSigner.organization, CommonName: windowsSigner.commonName, Country: windowsSigner.country}
}
