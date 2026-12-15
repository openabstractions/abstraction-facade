//go:build !darwin

package packaged

import (
	"errors"
	"os"
)

// bundleRoots answers no bundles: only macOS registers them.
func bundleRoots(string) ([]string, error) {
	return nil, errors.New("packaged: bundles are registered on macOS only")
}

// bundleProgramCarries proves no bundle program outside macOS.
var bundleProgramCarries = func(*os.File, string, string) error {
	return errors.New("packaged: a Developer ID signature is checked on macOS only")
}
