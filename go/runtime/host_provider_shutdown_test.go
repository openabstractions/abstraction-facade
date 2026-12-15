package runtime

import (
	"context"
	"sync"
	"testing"

	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
)

type shutdownPublicationProvider struct {
	started     chan struct{}
	closing     chan shutdownPublicationContexts
	release     <-chan struct{}
	mu          sync.Mutex
	provider    context.Context
	application context.Context
	once        sync.Once
}

type shutdownPublicationContexts struct{ provider, application error }

func (*shutdownPublicationProvider) Candidates() []resolverhost.Candidate { return nil }
func (*shutdownPublicationProvider) Watch(func())                         {}

func (p *shutdownPublicationProvider) Serve(ctx context.Context) error {
	p.mu.Lock()
	p.provider = ctx
	p.mu.Unlock()
	close(p.started)
	<-ctx.Done()
	return p.Close()
}

func (p *shutdownPublicationProvider) Close() error {
	p.mu.Lock()
	provider, application := p.provider, p.application
	p.mu.Unlock()
	if application != nil {
		p.once.Do(func() {
			p.closing <- shutdownPublicationContexts{provider: provider.Err(), application: application.Err()}
			<-p.release
		})
	}
	return nil
}

type shutdownPublicationApplication struct {
	started chan context.Context
	closed  chan struct{}
	once    sync.Once
}

func (a *shutdownPublicationApplication) Serve(ctx context.Context) error {
	a.started <- ctx
	<-ctx.Done()
	return a.Close()
}

func (a *shutdownPublicationApplication) Close() error {
	a.once.Do(func() { close(a.closed) })
	return nil
}

func TestHostQuiescesProviderPublicationBeforeApplicationLifetime(t *testing.T) {
	for _, resolverClose := range []bool{false, true} {
		name := "caller cancellation"
		if resolverClose {
			name = "resolver close"
		}
		t.Run(name, func(t *testing.T) {
			watchdog, stopWatchdog := testContext(t)
			defer stopWatchdog()
			caller, cancel := context.WithCancel(context.Background())
			defer cancel()
			release := make(chan struct{})
			providers := &shutdownPublicationProvider{started: make(chan struct{}), closing: make(chan shutdownPublicationContexts, 1), release: release}
			applications := &shutdownPublicationApplication{started: make(chan context.Context, 1), closed: make(chan struct{})}
			options := jobOptions(t)
			options.JobEndpoint, options.JobRoot, options.JobOwner = "", "", ""
			options.Providers = providers
			options.Applications, options.ApplicationsEndpoint = applications, fixtureSibling(t, options.Endpoint, "-apps")
			if assertDarwinNativeSocketRefusal(t, options) {
				return
			}
			host, err := Listen(options)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- host.Serve(caller) }()
			defer func() {
				close(release)
				cancel()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-watchdog.Done():
					t.Error("host did not join its fixture services", watchdog.Err())
				}
			}()
			select {
			case <-providers.started:
			case <-watchdog.Done():
				t.Fatal("provider did not start", watchdog.Err())
			}
			select {
			case application := <-applications.started:
				providers.mu.Lock()
				providers.application = application
				providers.mu.Unlock()
			case <-watchdog.Done():
				t.Fatal("application service did not start", watchdog.Err())
			}
			if resolverClose {
				if err := host.resolver.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				cancel()
			}
			select {
			case state := <-providers.closing:
				if resolverClose && caller.Err() != nil {
					t.Fatal("fixture canceled the caller while closing only the resolver")
				}
				if state.application != nil {
					t.Fatal("host canceled the application lifetime before provider publication drained", state.application)
				}
				if state.provider == nil {
					t.Fatal("host tried to close providers before canceling their Serve context")
				}
				select {
				case <-applications.closed:
					t.Fatal("host closed the application before provider publication drained")
				default:
				}
			case <-watchdog.Done():
				t.Fatal("host did not begin joining provider publication", watchdog.Err())
			}
		})
	}
}

func TestHostDoesNotStartProviderDependenciesForCanceledCaller(t *testing.T) {
	providers := &shutdownPublicationProvider{started: make(chan struct{})}
	applications := &shutdownPublicationApplication{started: make(chan context.Context, 1), closed: make(chan struct{})}
	options := jobOptions(t)
	options.JobEndpoint, options.JobRoot, options.JobOwner = "", "", ""
	options.Providers = providers
	options.Applications, options.ApplicationsEndpoint = applications, fixtureSibling(t, options.Endpoint, "-apps")
	if assertDarwinNativeSocketRefusal(t, options) {
		return
	}
	host, err := Listen(options)
	if err != nil {
		t.Fatal(err)
	}
	caller, cancel := context.WithCancel(context.Background())
	cancel()
	if err := host.Serve(caller); err != nil {
		t.Fatal(err)
	}
	select {
	case <-applications.started:
		t.Fatal("host started a dependent service for a canceled caller")
	case <-providers.started:
		t.Fatal("host started providers for a canceled caller")
	default:
	}
	select {
	case <-applications.closed:
	default:
		t.Fatal("host did not close the already constructed application service")
	}
}
