//go:build unix

package readyhint

import (
	"context"
	"path/filepath"

	"github.com/openabstractions/abstraction-storage/go/layout"
	watch "github.com/openabstractions/abstraction-watch/go"
)

// runtimeReadyChannelOf keys the marker by the whole endpoint. The installed
// forms keep the marker name earlier releases watch; every other endpoint
// gets its own marker in the endpoint's folder, or in the account's runtime
// root for a launchd service.
func runtimeReadyChannelOf(endpoint string) (runtimeReadyChannel, error) {
	root, err := layout.RuntimeEndpointRoot()
	if err != nil {
		return runtimeReadyChannel{}, err
	}
	return runtimeReadyChannelIn(root, endpoint), nil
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
