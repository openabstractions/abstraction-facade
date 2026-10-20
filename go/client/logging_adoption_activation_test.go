//go:build windows || linux

package client_test

// The logging package's adopted handler resolves through a facade Machine,
// whose resolvers share its remembered failed start (activation.go). These
// tests run that handler over a Machine with an installation selected and no
// runtime listening at its endpoint [LOG-S11, LOG-S12].

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	facade "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"
	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	"github.com/openabstractions/abstraction-facade/go/client"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
	logging "github.com/openabstractions/abstraction-logging/go"
)

// loggingAbsentSeq names each Windows fixture pipe with the process id and a
// counter; the wall clock repeats within one timer tick.
var loggingAbsentSeq atomic.Int64

func loggingAbsentEndpoint(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\oa-logging-activation-%d-%d`, os.Getpid(), loggingAbsentSeq.Add(1))
	}
	dir, err := os.MkdirTemp("", "oa-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "runtime.sock")
}

// loggingStoppedInstallation is an installation of this test binary with no
// runtime listening at its endpoint.
func loggingStoppedInstallation(t *testing.T) bootstrap.Selection {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	principal, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	selected := bootstrap.Selection{Endpoint: loggingAbsentEndpoint(t), Server: listen.ServerExpectation{Principal: identity.User{Kind: "windows", SID: principal.Uid}, Program: exe}}
	if runtime.GOOS == "linux" {
		selected.Server.Principal = identity.User{Kind: "posix", UID: os.Geteuid(), GID: -1}
	}
	return selected
}

type loggingSinkResolver struct{}

func (loggingSinkResolver) Resolve(request facade.ResolveRequest) (facade.ResolveResult, error) {
	return facade.ResolveResult{Status: facade.ResolutionStatusResolved, Reference: &facade.ServiceReference{Provider: "fixture", Capability: request.Capability,
		Contract: request.Contracts[0], Scope: facade.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: "activated-provider"}}, nil
}

func (r loggingSinkResolver) ResolveOnMachine(request facade.ResolveRequest, bindingName string) (facade.ResolveResult, error) {
	if bindingName != "" {
		return facade.ResolveResult{}, errors.New("fixture resolver has no paired machines")
	}
	return r.Resolve(request)
}

// loggingServeResolver answers one resolver exchange at endpoint, as an
// activated runtime would.
func loggingServeResolver(t *testing.T, endpoint string) <-chan error {
	t.Helper()
	listener, err := listen.Listen(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		defer listener.Close()
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		call, err := listen.ReceiveFramed(ctx, conn, listen.Program, 1<<20)
		if err != nil {
			done <- err
			return
		}
		defer call.Close()
		dispatcher := facade.ResolverDispatcher{Handler: loggingSinkResolver{}}
		reply, err := dispatcher.ExchangeFrame(call.Frame)
		if err == nil {
			err = call.Reply(reply)
		}
		done <- err
	}()
	return done
}

func selected(selection bootstrap.Selection) func(context.Context) (bootstrap.Selection, error) {
	return func(context.Context) (bootstrap.Selection, error) { return selection, nil }
}

func TestAdoptedHandlerActivatesAStoppedInstallationOnce(t *testing.T) {
	selection := loggingStoppedInstallation(t)
	var activations atomic.Int32
	var served <-chan error
	machine := client.DiscoverWith(selected(selection), func(ctx context.Context, got bootstrap.Selection) error {
		activations.Add(1)
		if got.Server.Program != selection.Server.Program {
			t.Errorf("activated %+v, want the selected installation %+v", got, selection)
		}
		// The handler's binding has the activation budget, not a write's bound.
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) <= 2*time.Second {
			t.Errorf("activation budget %v %v, want the default budget", deadline, ok)
		}
		served = loggingServeResolver(t, selection.Endpoint)
		return nil
	})
	handler := logging.NewDefaultHandler(&logging.Options{Program: "activation-test", Machine: machine})
	if err := handler.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if activations.Load() != 1 {
		t.Fatalf("activations %d", activations.Load())
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}

	selection = loggingStoppedInstallation(t)
	machine = client.DiscoverWith(selected(selection), func(ctx context.Context, _ bootstrap.Selection) error {
		// The record's binding activates once. The queue's later rebinds find
		// the fixture resolver gone and are refused here, so nothing else serves.
		if activations.Add(1) != 2 {
			return errors.New("fixture activates once")
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) <= 2*time.Second {
			t.Errorf("record activation budget %v %v, want the default budget", deadline, ok)
		}
		served = loggingServeResolver(t, selection.Endpoint)
		return nil
	})
	handler = logging.NewDefaultHandler(&logging.Options{Program: "activation-test", Machine: machine, OnFailure: func(error, logging.AsyncCounts) {}})
	// The resolved provider endpoint is a fixture nobody serves. The record is
	// queued at once, and the delivery goroutine's binding needed exactly one
	// activation.
	handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "after activation", 0))
	for deadline := time.Now().Add(5 * time.Second); activations.Load() < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never activated for the record: %d activations", activations.Load())
		}
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	// The write to the unserved provider fails, and its rebind may start the
	// runtime once more; that start fails and is remembered.
	time.Sleep(500 * time.Millisecond)
	if n := activations.Load(); n < 2 || n > 3 {
		t.Fatalf("record activations %d", n)
	}
	closing, cancelClose := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancelClose()
	handler.Close(closing)
}

// While the installed runtime cannot start, a log statement never waits on it.
// The record is queued at once, the start runs once and is remembered when it
// fails, and Close reports the failure with every queued record counted.
func TestAdoptedHandlerNeverBlocksWhileTheRuntimeCannotStart(t *testing.T) {
	var activations atomic.Int32
	started := make(chan struct{})
	machine := client.DiscoverWith(selected(loggingStoppedInstallation(t)), func(ctx context.Context, _ bootstrap.Selection) error {
		if activations.Add(1) == 1 {
			close(started)
		}
		// A start that takes longer than a delivery's write timeout, then fails.
		select {
		case <-time.After(6 * time.Second):
		case <-ctx.Done():
		}
		return fmt.Errorf("%w: the runtime exited at start", bootstrap.ErrActivationRefused)
	})
	var failures atomic.Int32
	h := logging.NewDefaultHandler(&logging.Options{Program: "blocked-start", Machine: machine, OnFailure: func(error, logging.AsyncCounts) { failures.Add(1) }})
	logger := slog.New(h)
	began := time.Now()
	for i := range 200 {
		logger.Info("record while the runtime cannot start", "i", i)
	}
	if took := time.Since(began); took > time.Second {
		t.Fatalf("200 log statements took %v while the runtime could not start", took)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the start never began")
	}
	// The delivery goroutine retries with backoff while the one start runs.
	time.Sleep(7 * time.Second)
	if n := activations.Load(); n != 1 {
		t.Fatalf("%d starts, want one start and its failure remembered", n)
	}
	counts := h.Counts()
	if counts.Accepted != 200 || counts.Queued != 200 || !counts.Failing || failures.Load() != 1 {
		t.Fatalf("counts %+v failures %d, want 200 queued and one failure transition", counts, failures.Load())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	began = time.Now()
	counts, err := h.Close(ctx)
	var refused *resolution.Error
	if !errors.As(err, &refused) || refused.Status != resolution.RuntimeUnavailable || !errors.Is(err, bootstrap.ErrActivationRefused) {
		t.Fatalf("Close: %v", err)
	}
	if counts.Failed != 200 || counts.Abandoned != 0 || counts.Written != 0 || time.Since(began) > 2*time.Second {
		t.Fatalf("Close counts %+v after %v", counts, time.Since(began))
	}
	if n := activations.Load(); n != 1 {
		t.Fatalf("Close started the runtime again within the retry wait: %d starts", n)
	}
}

// An installation selection that refuses, for any reason, is the resolution
// error of Close, with the record counted Failed and nothing bound; selection
// has a bounded budget.
func TestAdoptedHandlerRefusesAnUnselectedInstallation(t *testing.T) {
	for _, want := range []error{bootstrap.ErrNoTrustedInstallation, bootstrap.ErrAmbiguousInstallation, bootstrap.ErrUnsupportedSelection} {
		var called atomic.Int32
		machine := client.DiscoverWith(func(ctx context.Context) (bootstrap.Selection, error) {
			called.Add(1)
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) > 5*time.Second {
				t.Error("missing total waiting budget")
			}
			return bootstrap.Selection{}, want
		}, func(context.Context, bootstrap.Selection) error {
			t.Error("activated without a selected installation")
			return nil
		})
		handler := logging.NewDefaultHandler(&logging.Options{Program: "trust-test", Machine: machine, OnFailure: func(error, logging.AsyncCounts) {}})
		if err := handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "private record", 0)); err != nil {
			t.Fatalf("Handle refused the record: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		counts, err := handler.Close(ctx)
		cancel()
		if !errors.Is(err, want) || called.Load() < 1 || counts.Written != 0 || counts.Failed != 1 {
			t.Fatalf("unselected default: %v calls=%d counts=%+v", err, called.Load(), counts)
		}
	}
}

func TestAdoptedHandlerCanceledBeforeSelection(t *testing.T) {
	machine := client.DiscoverWith(func(context.Context) (bootstrap.Selection, error) {
		t.Error("selection after cancellation")
		return bootstrap.Selection{}, nil
	}, nil)
	handler := logging.NewDefaultHandler(&logging.Options{Program: "trust-test", Machine: machine})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := handler.Handle(ctx, slog.NewRecord(time.Now(), slog.LevelInfo, "canceled", 0)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
