//go:build unix

package readyhint

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/openabstractions/abstraction-storage/go/layout"
	watch "github.com/openabstractions/abstraction-watch/go"
)

func installedRuntimeReadyChannel(endpoint string) (runtimeReadyChannel, error) {
	dir := filepath.Dir(endpoint)
	if strings.HasPrefix(endpoint, "xpc:") {
		// Launchd's Mach service has no filesystem socket. Use the same
		// account-owned control directory for its readiness marker.
		var err error
		dir, err = layout.RuntimeEndpointRoot()
		if err != nil {
			return runtimeReadyChannel{}, err
		}
	}
	return runtimeReadyChannel{marker: filepath.Join(dir, ".runtime-v1-ready")}, nil
}

func (c runtimeReadyChannel) publish(ctx context.Context) error {
	next, err := nextReadyGeneration()
	if err != nil {
		return err
	}
	// The native directory notification follows the atomic replacement.
	return c.write(ctx, next, "")
}

func (c runtimeReadyChannel) watchPlatform(context.Context, string) (<-chan struct{}, func() error, error) {
	events, stop, err := watch.NativeDirEvents(filepath.Dir(c.marker), []string{c.marker})
	if err != nil {
		return nil, nil, err
	}
	return events, func() error {
		stop()
		for range events {
		}
		return nil
	}, nil
}
