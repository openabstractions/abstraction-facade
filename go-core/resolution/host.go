package resolution

import (
	"os"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
)

const LocalTransport = "oa-framed-local@1"

// DefaultEndpoint returns the generic current-user bootstrap location used by
// direct hosts and unverified clients. Identity lookup failure panics; new
// callers should use CheckedDefaultEndpoint to handle errors.
func DefaultEndpoint() string {
	endpoint, err := CheckedDefaultEndpoint()
	if err != nil {
		panic(err)
	}
	return endpoint
}

// CheckedDefaultEndpoint preserves an explicit environment endpoint. Otherwise
// it derives the generic current-user location used by direct hosts and
// unverified clients. Installed clients use bootstrap.SelectInstalled, whose
// endpoint and independent server expectation must stay together. Endpoint
// naming supplies no server trust by itself.
// A test binary without the live-test opt-in refuses default name derivation;
// an explicit environment endpoint remains a caller-owned choice.
func CheckedDefaultEndpoint() (string, error) {
	if endpoint := os.Getenv(bootstrap.RuntimeEndpointVariable); endpoint != "" {
		return endpoint, nil
	}
	return bootstrap.Endpoint("runtime-v1")
}
