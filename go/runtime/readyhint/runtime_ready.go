package readyhint

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"

	cas "github.com/openabstractions/abstraction-cas/go"
	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	"github.com/openabstractions/abstraction-storage/go/layout"
)

const (
	runtimeReadyInitial = "00000000000000000000000000000000"
	runtimeReadyLimit   = 66
)

type runtimeReadyChannel struct {
	marker string
	name   string
}

// PublishRuntimeReady publishes a wake hint after the installed runtime has
// initialized its listeners. The runtime instance claim serializes writers.
// The hint does not establish process identity or capability readiness.
func PublishRuntimeReady(ctx context.Context, endpoint string) error {
	channel, err := selectedRuntimeReadyChannel(endpoint)
	if err != nil {
		return err
	}
	return channel.publish(ctx)
}

// WatchRuntimeReady arms one notification for the next observed publication
// on the installed endpoint, with a marker readback after arming. A change
// delivers one value and closes the channel. If the source stops first, the
// channel closes without a value. Cleanup joins the source and reports errors.
// Arm before probing the endpoint. After a wake, arm again before re-proving
// the native runtime generation. The marker is never a proof of readiness.
func WatchRuntimeReady(ctx context.Context, endpoint string) (<-chan struct{}, func() error, error) {
	channel, err := selectedRuntimeReadyChannel(endpoint)
	if err != nil {
		return nil, nil, err
	}
	return channel.watch(ctx)
}

func selectedRuntimeReadyChannel(endpoint string) (runtimeReadyChannel, error) {
	installed, err := bootstrap.InstalledEndpoint("runtime-v1")
	if err != nil {
		return runtimeReadyChannel{}, err
	}
	if endpoint != installed {
		return runtimeReadyChannel{}, errors.New("bootstrap: readiness hint requires the installed runtime endpoint")
	}
	channel, err := installedRuntimeReadyChannel(endpoint)
	if err != nil {
		return runtimeReadyChannel{}, err
	}
	dir := filepath.Dir(channel.marker)
	if err := layout.Ensure(dir, dir); err != nil {
		return runtimeReadyChannel{}, err
	}
	return channel, nil
}

func (c runtimeReadyChannel) read(ctx context.Context) (current, previous string, err error) {
	body, err := cas.ReadLimitContext(ctx, c.marker, runtimeReadyLimit)
	if err != nil {
		return "", "", err
	}
	if body == nil {
		return runtimeReadyInitial, "", nil
	}
	current, previous, split := strings.Cut(strings.TrimSuffix(string(body), "\n"), "\n")
	if !validReadyGeneration(current) || split && (!validReadyGeneration(previous) || previous == current) {
		return "", "", errors.New("bootstrap: invalid runtime readiness marker")
	}
	return current, previous, nil
}

func validReadyGeneration(value string) bool {
	var token [16]byte
	if len(value) != hex.EncodedLen(len(token)) {
		return false
	}
	_, err := hex.Decode(token[:], []byte(value))
	return err == nil && hex.EncodeToString(token[:]) == value
}

func nextReadyGeneration() (string, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(token[:]), nil
}

func (c runtimeReadyChannel) write(ctx context.Context, current, previous string) error {
	value := current + "\n"
	if previous != "" {
		value += previous + "\n"
	}
	return cas.ChangeLimitContext(ctx, c.marker, runtimeReadyLimit, func([]byte) ([]byte, error) {
		return []byte(value), nil
	})
}

func (c runtimeReadyChannel) watch(ctx context.Context) (<-chan struct{}, func() error, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	baseline, _, err := c.read(ctx)
	if err != nil {
		return nil, nil, err
	}
	lifetime, cancel := context.WithCancel(ctx)
	events, release, err := c.watchPlatform(lifetime, baseline)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	changed := make(chan struct{}, 1)
	done := make(chan struct{})
	var stopped error
	go func() {
		defer close(done)
		defer close(changed)
		defer func() { stopped = errors.Join(stopped, release()) }()
		for {
			current, _, err := c.read(lifetime)
			if err != nil {
				if lifetime.Err() == nil {
					stopped = err
				}
				return
			}
			if current != baseline {
				if lifetime.Err() == nil {
					changed <- struct{}{}
				}
				return
			}
			select {
			case <-lifetime.Done():
				return
			case _, ok := <-events:
				if !ok {
					return
				}
			}
		}
	}()
	return changed, func() error {
		cancel()
		<-done
		return stopped
	}, nil
}
