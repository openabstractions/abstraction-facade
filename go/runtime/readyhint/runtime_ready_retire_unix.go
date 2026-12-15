//go:build unix

package readyhint

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// retireRuntimeReady removes the marker of endpoint. The installed forms keep
// theirs: earlier releases watch it.
func retireRuntimeReady(_ context.Context, endpoint string) error {
	c, err := runtimeReadyChannelOf(endpoint)
	if err != nil {
		return err
	}
	if filepath.Base(c.marker) == ".runtime-v1-ready" {
		return nil
	}
	info, err := os.Lstat(c.marker)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	if err := os.Remove(c.marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// removeEndedRuntimeReady has nothing to remove: each marker lies in its
// endpoint's own folder, or in the account's runtime root for a launchd
// service, and goes with them.
func removeEndedRuntimeReady(context.Context, []string) (int, error) { return 0, nil }
