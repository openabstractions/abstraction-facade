// Package runtimefollow follows the account's installed runtime across
// starts by its operating-system ready signal.
package runtimefollow

import (
	"context"
	"errors"
	"sync"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	"github.com/openabstractions/abstraction-facade/go/client"
	"github.com/openabstractions/abstraction-facade/go/runtime/readyhint"
	identity "github.com/openabstractions/abstraction-identity"
)

// RuntimeFollower follows the account's installed runtime across starts. A
// generation is one verified runtime process occurrence. The follower wakes
// only on the runtime's operating-system ready signal; it never polls.
type RuntimeFollower struct {
	mu      sync.Mutex
	process identity.Process
	current uint64
	changed chan struct{}
	done    chan struct{}
	err     error
}

// ErrRuntimeFollowEnded is Next's answer once the follower can no longer
// observe the runtime: its context ended, the platform has no ready signal,
// or this process cannot open it. The caller then waits by backoff.
var ErrRuntimeFollowEnded = errors.New("runtime follower: the ready signal is unavailable")

// Follow starts the follower for the account's installed runtime. It
// runs until ctx ends.
func Follow(ctx context.Context) *RuntimeFollower {
	f := newRuntimeFollower()
	go f.followInstalled(ctx, bootstrap.SelectInstalled, readyhint.WatchRuntimeReady, proveRuntimeOccurrence)
	return f
}

// followInstalled reads the installed selection again before each check, so
// an upgrade that moves the install folder is followed to its new endpoint.
// The proof uses the selection its ready signal was armed on.
func (f *RuntimeFollower) followInstalled(ctx context.Context, selectInstalled func(context.Context) (bootstrap.Selection, error), watch func(context.Context, string) (<-chan struct{}, func() error, error), prove func(context.Context, bootstrap.Selection) (identity.Process, error)) {
	var selection bootstrap.Selection
	ready := func(ctx context.Context) (<-chan struct{}, func() error, error) {
		current, err := selectInstalled(ctx)
		if err != nil {
			return nil, nil, err
		}
		selection = current
		return watch(ctx, selection.Endpoint)
	}
	f.follow(ctx, ready, func(ctx context.Context) (identity.Process, error) {
		return prove(ctx, selection)
	})
}

func newRuntimeFollower() *RuntimeFollower {
	return &RuntimeFollower{changed: make(chan struct{}), done: make(chan struct{})}
}

// Generation is the current verified generation; zero until the first proof.
func (f *RuntimeFollower) Generation() uint64 {
	current, _ := f.snapshot()
	return current
}

// Next returns when a verified generation later than after exists. It
// answers ErrRuntimeFollowEnded, joined with the cause, when the follower
// stops first, and ctx's error when ctx ends first.
func (f *RuntimeFollower) Next(ctx context.Context, after uint64) (uint64, error) {
	for {
		current, changed := f.snapshot()
		if current > after {
			return current, nil
		}
		select {
		case <-changed:
		case <-f.done:
			if current, _ := f.snapshot(); current > after {
				return current, nil
			}
			return 0, errors.Join(ErrRuntimeFollowEnded, f.err)
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

func (f *RuntimeFollower) snapshot() (uint64, <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.current, f.changed
}

func (f *RuntimeFollower) end(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
	close(f.done)
}

func (f *RuntimeFollower) observe(process identity.Process) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.current != 0 && f.process.PID == process.PID && f.process.StartTime.Equal(process.StartTime) && f.process.Generation == process.Generation {
		return
	}
	f.process = process
	f.current++
	close(f.changed)
	f.changed = make(chan struct{})
}

// follow arms the ready signal before each proof, so a start between the
// proof and the wait still wakes it.
func (f *RuntimeFollower) follow(ctx context.Context, ready func(context.Context) (<-chan struct{}, func() error, error), prove func(context.Context) (identity.Process, error)) {
	var cause error
	defer func() { f.end(cause) }()
	for ctx.Err() == nil {
		changed, stop, err := ready(ctx)
		if err != nil {
			cause = err
			return
		}
		if process, err := prove(ctx); err == nil {
			f.observe(process)
		}
		var observed bool
		select {
		case _, observed = <-changed:
		case <-ctx.Done():
		}
		_ = stop()
		if !observed {
			cause = ctx.Err()
			return
		}
	}
	cause = ctx.Err()
}

// proveRuntimeOccurrence reads the runtime's process on a verified session.
// It starts no runtime.
func proveRuntimeOccurrence(ctx context.Context, selection bootstrap.Selection) (identity.Process, error) {
	binding, err := client.NewVerified(selection.Endpoint, selection.Server).ResolveService(ctx, client.ApplicationsV3Contract, client.Requirements{Scope: client.ScopeLocal})
	if err != nil {
		return identity.Process{}, err
	}
	session, err := binding.Transport().OpenSession(ctx)
	if err != nil {
		return identity.Process{}, err
	}
	defer session.Close()
	pin, err := session.RetainParkedServerProcess()
	if err != nil {
		return identity.Process{}, err
	}
	defer pin.Close()
	process, err := pin.Captured().Process.AtLeast(identity.ProofKernel)
	if err != nil {
		return identity.Process{}, err
	}
	if alive, err := pin.Alive(); err != nil || !alive || process.Recycled || process.PID <= 0 || process.Generation == 0 && process.StartTime.IsZero() {
		return identity.Process{}, errors.Join(errors.New("runtime occurrence is unreadable"), err)
	}
	return process, nil
}
