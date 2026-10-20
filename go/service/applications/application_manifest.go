package applications

import (
	"errors"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/applications"
)

// ParseHostActivationResult reads the dedicated host delivery answer. Applied
// requires completed owning-handler delivery and an empty reason. Native current
// authority, owned-session identity and GUI readiness remain receiving owners.
func ParseHostActivationResult(data []byte) (*wire.HostActivationResult, error) {
	v, err := wire.DecodeHostActivationResult(data)
	if err != nil {
		return nil, err
	}
	if v.Outcome == wire.HostActivationOutcomeApplied && v.Reason != "" {
		return nil, errors.New("activation:reason")
	}
	return v, nil
}
