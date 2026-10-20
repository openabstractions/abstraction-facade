//go:build !windows

package bootstrap

import (
	"path/filepath"

	"github.com/openabstractions/abstraction-storage/go/layout"
)

// Endpoint names an account-owned socket namespace without creating it.
func Endpoint(service string) (string, error) {
	if err := installedEndpointTestPermission(); err != nil {
		return "", err
	}
	return derivedEndpoint(service)
}

func derivedEndpoint(service string) (string, error) {
	if err := validService(service); err != nil {
		return "", err
	}
	dir, err := layout.RuntimeEndpointRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, service+".sock"), nil
}
