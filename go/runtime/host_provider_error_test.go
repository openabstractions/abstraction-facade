package runtime

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
)

const providerDiagnosticJoinBudget = 5 * time.Second

type errorPublishingProvider struct {
	started    chan struct{}
	changes    chan resolverhost.Candidate
	published  chan struct{}
	changed    func()
	candidates atomic.Pointer[resolverhost.Candidate]
}

func (p *errorPublishingProvider) Candidates() []resolverhost.Candidate {
	if candidate := p.candidates.Load(); candidate != nil {
		return []resolverhost.Candidate{*candidate}
	}
	return nil
}

func (p *errorPublishingProvider) Watch(changed func()) { p.changed = changed }

func (p *errorPublishingProvider) Serve(ctx context.Context) error {
	close(p.started)
	for {
		select {
		case <-ctx.Done():
			return nil
		case change := <-p.changes:
			p.candidates.Store(&change)
			p.changed()
			p.published <- struct{}{}
		}
	}
}

func (p *errorPublishingProvider) Close() error {
	p.candidates.Store(nil)
	return nil
}

func TestProviderCatalogueErrorCallbackCanCloseHost(t *testing.T) {
	ctx, cancel := testContext(t)
	defer cancel()
	provider := &errorPublishingProvider{
		started:   make(chan struct{}),
		changes:   make(chan resolverhost.Candidate, 1),
		published: make(chan struct{}, 2),
	}
	options := socketJobOptions(t)
	options.JobEndpoint, options.JobRoot, options.JobOwner = "", "", ""
	options.Providers = provider
	var host *Host
	var called atomic.Bool
	entered := make(chan error, 1)
	closed := make(chan error, 1)
	options.OnError = func(err error) {
		if err.Error() == "resolution: invalid registration" && called.CompareAndSwap(false, true) {
			entered <- err
			closed <- host.Close()
		}
	}
	if assertDarwinNativeSocketRefusal(t, options) {
		return
	}
	var err error
	host, err = Listen(options)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- host.Serve(ctx) }()
	rescue := make(chan struct{})
	defer func() {
		close(rescue)
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(providerDiagnosticJoinBudget):
			t.Error("host did not finish its fixture shutdown")
		}
	}()
	select {
	case <-provider.started:
	case <-ctx.Done():
		t.Fatal("provider did not start", ctx.Err())
	}

	// Normally this gate follows the real provider exit. A failed test may
	// release it during cleanup so the reentrant Close can leave its stack.
	host.lifecycle.Lock()
	providerDone := host.providersDone
	join := make(chan struct{})
	host.providersDone = join
	host.lifecycle.Unlock()
	go func() {
		select {
		case <-providerDone:
		case <-rescue:
		}
		close(join)
	}()

	const capability = "fixture.provider"
	const contract = "fixture.provider/read@1"
	provider.changes <- resolverhost.Candidate{Ready: true, Reference: wire.ServiceReference{
		Provider: "fixture", Capability: capability, Contract: contract, Scope: wire.ScopeLocal,
		Transport: resolution.LocalTransport, Endpoint: options.Endpoint + "-fixture",
	}}
	select {
	case <-provider.published:
	case <-ctx.Done():
		t.Fatal("valid provider update did not return", ctx.Err())
	}
	resolved, err := resolution.NewClient(options.Endpoint, providerDiagnosticJoinBudget).Resolve(ctx, wire.ResolveRequest{
		Capability: capability, Contracts: []string{contract}, Scope: wire.ScopeLocal,
	})
	if err != nil || resolved.Status != wire.ResolutionStatusResolved || resolved.Reference == nil || resolved.Reference.Provider != "fixture" {
		t.Fatal("valid provider update was not visible when the watcher returned", resolved, err)
	}

	provider.changes <- resolverhost.Candidate{}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("invalid provider catalogue did not reach OnError", ctx.Err())
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(providerDiagnosticJoinBudget):
		t.Fatal("provider catalogue OnError could not close the host while its own provider Serve was joined")
	}
}
