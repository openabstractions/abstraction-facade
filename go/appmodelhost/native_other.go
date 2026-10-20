//go:build !windows || (!amd64 && !arm64)

package appmodelhost

import "errors"

func nativePlatformError() error {
	return errors.New("AppModel owned host requires Windows amd64 or arm64")
}

func openNative(library, instance, name, version string) (nativeHost, error) {
	return nil, nativePlatformError()
}
