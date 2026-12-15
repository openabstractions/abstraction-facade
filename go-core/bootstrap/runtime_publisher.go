package bootstrap

import (
	"github.com/openabstractions/abstraction-facade/go-core/ownpublisher"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
)

// releaseAnchor is OA's Linux release authority and subject.
var releaseAnchor = ownpublisher.LinuxReleaseAnchor

// The installed lookups ask for OpenAbstractions' own runtime; this names
// the publisher their expectation checks and the release certificate a
// Linux runtime's detached signature chains to.
func init() { setRuntimePublisher() }

func setRuntimePublisher() {
	identity.SetReleaseSigner(releaseAnchor())
	listen.SetRuntimePublisher(ownpublisher.Signed)
}
