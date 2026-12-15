package bootstrap

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

// Starts that overlap in one process run the installed start once and share
// its outcome.
func TestActivationFlightsRunOneStartAtATime(t *testing.T) {
	var f activationFlights
	var runs atomic.Int32
	release := make(chan struct{})
	started := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 5)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = f.do(t.Context(), `C:\OA\tools\openabstractions.exe`, func(context.Context) error {
				if runs.Add(1) == 1 {
					close(started)
				}
				<-release
				return nil
			})
		}()
		if i == 0 {
			<-started
		}
	}
	for {
		f.mu.Lock()
		n := 0
		for _, running := range f.flights {
			n = running.waiters
		}
		f.mu.Unlock()
		if n == len(errs)-1 {
			break
		}
	}
	close(release)
	wg.Wait()
	if got := runs.Load(); got != 1 {
		t.Fatalf("overlapping starts ran %d times, want 1", got)
	}
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// A start that ends on its first caller's short deadline leaves a waiter with
// a longer deadline to start again, and that waiter sees its own outcome.
func TestActivationFlightWaiterOutlivesFirstDeadline(t *testing.T) {
	var f activationFlights
	short, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	first := make(chan error, 1)
	go func() {
		first <- f.do(short, `C:\OA\tools\openabstractions.exe`, func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	<-started
	second := make(chan error, 1)
	var runs atomic.Int32
	go func() {
		second <- f.do(t.Context(), `C:\OA\tools\openabstractions.exe`, func(context.Context) error {
			runs.Add(1)
			return nil
		})
	}()
	for {
		f.mu.Lock()
		n := 0
		for _, running := range f.flights {
			n = running.waiters
		}
		f.mu.Unlock()
		if n == 1 {
			break
		}
	}
	cancel()
	if err := <-first; err != context.Canceled {
		t.Fatalf("first caller: %v", err)
	}
	if err := <-second; err != nil || runs.Load() != 1 {
		t.Fatalf("waiter got %v after %d starts of its own, want its own start", err, runs.Load())
	}
}
