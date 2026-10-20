package bootstrap

import "crypto/sha256"

// EndpointNameFingerprintForTest inspects platform naming without returning a
// transport address. It exists only in this package's test build, including its
// external agreement test; consumer packages cannot import it.
func EndpointNameFingerprintForTest(service string, installed bool) ([32]byte, error) {
	derive := derivedEndpoint
	if installed {
		derive = derivedInstalledEndpoint
	}
	name, err := derive(service)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256([]byte(name)), nil
}
