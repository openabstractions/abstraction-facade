package runtimefollow

import (
	"context"
	"testing"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	identity "github.com/openabstractions/abstraction-identity"
)

// The follower wakes on the runtime's ready signal, and Next
// returns after a second runtime publishes, and not before.
func TestRuntimeFollowerNextWakesOnSecondRuntimeReady(t *testing.T) {
	// One armed notification per call, as readyhint.WatchRuntimeReady arms.
	armed := make(chan chan struct{}, 4)
	ready := func(context.Context) (<-chan struct{}, func() error, error) {
		c := make(chan struct{}, 1)
		armed <- c
		return c, func() error { return nil }, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pid := make(chan int, 1)
	pid <- 100
	proved := make(chan struct{}, 4)
	f := newRuntimeFollower()
	go f.follow(ctx, ready, func(context.Context) (identity.Process, error) {
		p := <-pid
		pid <- p
		defer func() { proved <- struct{}{} }()
		return identity.Process{PID: p, Generation: uint32(p)}, nil
	})
	<-proved
	first, err := f.Next(ctx, 0)
	if err != nil || first != 1 {
		t.Fatalf("first generation = %d, %v", first, err)
	}
	early, stop := context.WithCancel(ctx)
	stop()
	if g, err := f.Next(early, first); err == nil {
		t.Fatalf("Next returned generation %d before a second runtime", g)
	}
	<-pid
	pid <- 200
	(<-armed) <- struct{}{}
	second, err := f.Next(ctx, first)
	if err != nil || second != 2 {
		t.Fatalf("second generation = %d, %v", second, err)
	}
}

// An upgrade that moves the install folder is followed: the follower reads
// the installed selection again after the ready signal, watches the new
// endpoint and proves the runtime there.
func TestRuntimeFollowerRereadsTheInstalledSelection(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	endpoint := make(chan string, 1)
	endpoint <- "old"
	selectInstalled := func(context.Context) (bootstrap.Selection, error) {
		e := <-endpoint
		endpoint <- e
		return bootstrap.Selection{Endpoint: e}, nil
	}
	armed := make(chan chan struct{}, 4)
	watched := make(chan string, 4)
	watch := func(_ context.Context, e string) (<-chan struct{}, func() error, error) {
		c := make(chan struct{}, 1)
		watched <- e
		armed <- c
		return c, func() error { return nil }, nil
	}
	pids := map[string]int{"old": 100, "new": 200}
	f := newRuntimeFollower()
	go f.followInstalled(ctx, selectInstalled, watch, func(_ context.Context, s bootstrap.Selection) (identity.Process, error) {
		return identity.Process{PID: pids[s.Endpoint], Generation: uint32(pids[s.Endpoint])}, nil
	})
	if first, err := f.Next(ctx, 0); err != nil || first != 1 || <-watched != "old" {
		t.Fatalf("first generation = %d, %v", first, err)
	}
	<-endpoint
	endpoint <- "new"
	(<-armed) <- struct{}{}
	if second, err := f.Next(ctx, 1); err != nil || second != 2 || <-watched != "new" {
		t.Fatalf("second generation = %d, %v", second, err)
	}
}
