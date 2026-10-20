package resolution

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
	"github.com/openabstractions/abstraction-identity/listen"
)

const LocalTransport = "oa-framed-local@1"

// DefaultEndpoint returns the generic current-user bootstrap location used by
// direct hosts and unverified clients. Identity lookup failure panics; new
// callers should use CheckedDefaultEndpoint to handle errors.
func DefaultEndpoint() string {
	endpoint, err := CheckedDefaultEndpoint()
	if err != nil {
		panic(err)
	}
	return endpoint
}

// CheckedDefaultEndpoint preserves an explicit environment endpoint. Otherwise
// it derives the generic current-user location used by direct hosts and
// unverified clients. Installed clients use bootstrap.SelectInstalled, whose
// endpoint and independent server expectation must stay together. Endpoint
// naming supplies no server trust by itself.
// A test binary without the live-test opt-in refuses default name derivation;
// an explicit environment endpoint remains a caller-owned choice.
func CheckedDefaultEndpoint() (string, error) {
	if endpoint := os.Getenv(bootstrap.RuntimeEndpointVariable); endpoint != "" {
		return endpoint, nil
	}
	return bootstrap.Endpoint("runtime-v1")
}

// Host serves runtime-owned registrations. Clients cannot register providers.
// Update replaces a whole immutable snapshot after the runtime changes readiness.
type Host struct {
	listener listen.Listener
	catalog  atomic.Pointer[Catalog]
	policy   PeerPolicy
	ctx      context.Context
	cancel   context.CancelFunc
	once     sync.Once
	workers  sync.WaitGroup
	started  atomic.Bool
	// OnError must be assigned before Serve and may be called concurrently.
	OnError func(error)
}

func Listen(endpoint string, catalog *Catalog, policy PeerPolicy) (*Host, error) {
	if catalog == nil || policy == nil {
		return nil, errors.New("resolution: catalogue and peer policy required")
	}
	l, err := listen.ListenFramed(endpoint, listen.Program)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	// A client may keep its connection for later calls; each call is still
	// received, bound, checked and answered on its own (FRAMING.md "Sessions").
	h := &Host{listener: listen.Sessions(l, listen.SessionOptions{}), policy: policy, ctx: ctx, cancel: cancel}
	h.catalog.Store(catalog)
	return h, nil
}

func (h *Host) Update(catalog *Catalog) error {
	if catalog == nil {
		return errors.New("resolution: nil catalogue")
	}
	h.catalog.Store(catalog)
	return nil
}

func (h *Host) Close() error {
	var err error
	h.once.Do(func() { h.cancel(); err = h.listener.Close() })
	return err
}

func (h *Host) Serve(ctx context.Context) error {
	if !h.started.CompareAndSwap(false, true) {
		return errors.New("resolution: host already served")
	}
	stop := context.AfterFunc(ctx, func() { _ = h.Close() })
	defer stop()
	defer h.workers.Wait()
	defer h.Close()
	// Bound active connections, including clients which never send a frame.
	slots := listen.NewCallAdmission(64)
	for {
		conn, err := h.listener.Accept()
		if err != nil {
			if h.ctx.Err() != nil || ctx.Err() != nil {
				return nil
			}
			return err
		}
		if h.ctx.Err() != nil {
			_ = conn.Close()
			return nil
		}
		release, admitted := slots.Take(conn)
		if !admitted {
			continue
		}
		h.workers.Add(1)
		go func() {
			defer h.workers.Done()
			defer release()
			defer conn.Close()
			callCtx, cancel := context.WithTimeout(h.ctx, 5*time.Second)
			defer cancel()
			if err := HandleConnection(callCtx, conn, h.catalog.Load(), h.policy); err != nil && h.OnError != nil && h.ctx.Err() == nil {
				h.OnError(err)
			}
		}()
	}
}
