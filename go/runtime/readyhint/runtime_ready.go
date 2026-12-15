package readyhint

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"

	cas "github.com/openabstractions/abstraction-cas/go"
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

// PublishRuntimeReady publishes a wake hint on the channel of endpoint, the
// endpoint the runtime serves, after it has initialized its listeners. The runtime instance claim serializes writers.
// The hint does not establish process identity or capability readiness.
func PublishRuntimeReady(ctx context.Context, endpoint string) error {
	channel, err := selectedRuntimeReadyChannel(endpoint)
	if err != nil {
		return err
	}
	return channel.publish(ctx)
}

// WatchRuntimeReady arms one notification for the next observed publication
// on endpoint's channel, the endpoint the caller's calls go to, with a marker
// readback after arming. A change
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

// RetireRuntimeReady removes the ready channel of endpoint when the runtime
// serving it ends, after waking its watchers so they arm again for the next
// runtime. Its caller keeps the installed endpoint's channel, which earlier
// releases watch; on POSIX the installed forms always stay.
func RetireRuntimeReady(ctx context.Context, endpoint string) error {
	if endpoint == "" {
		return errors.New("bootstrap: readiness hint requires a runtime endpoint")
	}
	return retireRuntimeReady(ctx, endpoint)
}

// RemoveEndedRuntimeReady removes, at a runtime's start, the ready channels
// whose recorded runtime is proven ended, and reports how many it removed.
// The channels of keep stay. A channel whose runtime record cannot be read
// stays, and only files of the exact names this package writes, directly in
// the account's ready folder, are removed; a link is never followed.
func RemoveEndedRuntimeReady(ctx context.Context, keep ...string) (int, error) {
	return removeEndedRuntimeReady(ctx, keep)
}

func selectedRuntimeReadyChannel(endpoint string) (runtimeReadyChannel, error) {
	if endpoint == "" {
		return runtimeReadyChannel{}, errors.New("bootstrap: readiness hint requires a runtime endpoint")
	}
	channel, err := runtimeReadyChannelOf(endpoint)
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
