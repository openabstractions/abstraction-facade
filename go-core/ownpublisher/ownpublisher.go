// Package ownpublisher answers whether an image is OA's own. The answer
// comes only from the image's verified signature: OA's release signer, or a
// development key whose trust list entry names OA's development publisher.
// No name, folder or catalogue entry answers it.
package ownpublisher

import (
	"crypto/x509"
	"encoding/base64"
	"log"
	"sync"

	identity "github.com/openabstractions/abstraction-identity"
)

// noAppleTeam writes the log line for a build without an Apple team once.
var noAppleTeam sync.Once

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
		if appleTeam == "" {
			noAppleTeam.Do(func() {
				log.Printf("ownpublisher: this build names no Apple team; no macOS program counts as OA's release")
			})
			return false
		}
		return code.TeamID == appleTeam && code.TeamAnchored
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

// LinuxReleaseAnchor is the issuing CA of OA's release certificate and the
// certificate's DER subject, which identity's SetReleaseSigner takes for
// Linux programs' detached release signatures. Both are empty while the
// signing record holds no CA.
func LinuxReleaseAnchor() ([]*x509.Certificate, []byte) {
	der, err := base64.StdEncoding.DecodeString(linuxReleaseCA)
	if err != nil || len(der) == 0 {
		return nil, nil
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil
	}
	subject, err := base64.StdEncoding.DecodeString(linuxReleaseSubject)
	if err != nil || len(subject) == 0 {
		return nil, nil
	}
	return []*x509.Certificate{ca}, subject
}
