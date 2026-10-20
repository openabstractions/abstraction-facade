//go:build !darwin

package bootstrap

// InstalledEndpoint returns the endpoint published by the installed runtime.
// Non-Darwin installations use the ordinary per-user transport convention.
func InstalledEndpoint(service string) (string, error) {
	if err := installedEndpointTestPermission(); err != nil {
		return "", err
	}
	return derivedInstalledEndpoint(service)
}

func derivedInstalledEndpoint(service string) (string, error) { return derivedEndpoint(service) }
