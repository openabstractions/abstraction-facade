package runtime

import (
	"errors"
	"testing"

	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
)

func TestProviderDiagnosticsPreserveFirstErrorAndBoundPending(t *testing.T) {
	q := &providerDiagnostics{ready: make(chan struct{}, 1)}
	first := errors.New("first registration failure")
	second := errors.New("second registration failure")
	third := errors.New("third registration failure")
	q.submit(first)
	q.submit(second)
	q.submit(errors.New(first.Error()))
	q.submit(third)
	q.submit(errors.New("another registration failure"))
	for _, want := range []error{first, second} {
		select {
		case <-q.ready:
		default:
			t.Fatal("pending diagnostic did not signal its owner")
		}
		if got := q.take(); got != want {
			t.Fatalf("diagnostic order or error identity changed: got %v, want %v", got, want)
		}
	}
	q.seal()
	q.submit(errors.New("late diagnostic"))
	if got := q.take(); got != nil || q.coalesced != 1 || q.saturated != 1 || q.discarded != 2 {
		t.Fatal("unexpected diagnostic dispositions", got, q.coalesced, q.saturated, q.discarded)
	}
}

func TestHostCloseBeforeServeDiscardsProviderCatalogueDiagnostics(t *testing.T) {
	provider := &errorPublishingProvider{}
	options := jobOptions(t)
	options.JobEndpoint, options.JobRoot, options.JobOwner = "", "", ""
	options.Providers = provider
	delivered := make(chan error, 2)
	options.OnError = func(err error) {
		if err.Error() == "resolution: invalid registration" {
			delivered <- err
		}
	}
	if assertDarwinNativeSocketRefusal(t, options) {
		return
	}
	host, err := Listen(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })
	provider.candidates.Store(&resolverhost.Candidate{})
	provider.changed()
	if len(host.providerDiagnostics.pending) != 1 {
		t.Fatal("pre-Serve provider error was not retained as a dynamic diagnostic")
	}
	if err := host.Close(); err != nil {
		t.Fatal(err)
	}
	provider.candidates.Store(&resolverhost.Candidate{})
	provider.changed()
	if q := host.providerDiagnostics; !q.sealed || len(q.pending) != 0 || q.discarded != 2 {
		t.Fatal("pre-Serve or late provider diagnostic survived direct Close")
	}
	select {
	case err := <-delivered:
		t.Fatal("provider diagnostic ran without a Serve owner", err)
	default:
	}
}
