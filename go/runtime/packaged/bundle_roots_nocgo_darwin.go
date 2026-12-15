//go:build darwin && !cgo

package packaged

import (
	"errors"
	"os"
)

// bundleProgramCarries needs the Security framework.
var bundleProgramCarries = func(*os.File, string, string) error {
	return errors.New("packaged: this build checks no Developer ID signature")
}

// bundleRoots needs Launch Services.
func bundleRoots(string) ([]string, error) {
	return nil, errors.New("packaged: this build reads no Launch Services registrations")
}
