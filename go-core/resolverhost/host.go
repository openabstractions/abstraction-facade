package resolverhost

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"

	wire "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
)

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
			callCtx, cancel := context.WithCancel(h.ctx)
			defer cancel()
			if err := HandleConnection(callCtx, conn, h.catalog.Load(), h.policy); err != nil && h.OnError != nil && h.ctx.Err() == nil {
				h.OnError(err)
			}
		}()
	}
}

// PeerPolicy makes registration access decisions using receiving-side evidence.
// The host supplies it; the wire request has no field for an asserted principal.
type PeerPolicy func(*identity.Peer, wire.ServiceReference) bool

// HandleConnection serves one bounded, identity-bound resolution exchange.
// The hosting runtime owns activation, the listener and catalogue refresh.
func HandleConnection(ctx context.Context, conn listen.Conn, catalog *Catalog, policy PeerPolicy) error {
	call, err := listen.ReceiveFramed(ctx, conn, listen.Program, 1<<20)
	if err != nil {
		return err
	}
	defer call.Close()
	// The caller echo and the endpoint description need no peer policy. The
	// description's resolver refuses every reference and is never called.
	echo := &wire.CallerDispatcher{Handler: callerEcho{call}}
	if name, err := wire.ServiceName(call.Frame); err == nil && (name == echo.ServiceContract() || name == wire.EndpointContract || name == wire.EndpointV2Contract) {
		reply, err := wire.ServeEndpointContext(listen.CallContext(call), call.Frame, "openabstractions", "",
			&wire.ResolverDispatcher{Handler: catalog.ForCaller(func(wire.ServiceReference) bool { return false })}, echo)
		if err != nil {
			return err
		}
		return call.Reply(reply)
	}
	peer, err := call.Peer()
	if err != nil {
		return err
	}
	resolver := catalog.ForCaller(func(ref wire.ServiceReference) bool {
		return policy != nil && policy(peer, ref)
	})
	dispatch := wire.ResolverDispatcher{Handler: resolver}
	reply, err := dispatch.ExchangeFrameContext(listen.CallContext(call), call.Frame)
	if err != nil {
		return err
	}
	return call.Reply(reply)
}

// ObserveCaller states what the receiving boundary bound for peer, in the shape
// of the resolver endpoint's caller echo. A nil peer is unavailable. Account,
// program and pid are reported only at the proof listen.Program requires, the
// evidence every runtime-hosted local service acts on; the attribute list
// carries the proof actually established and this platform's ceiling for each.
func ObserveCaller(peer *identity.Peer) wire.CallerObservation {
	refused := wire.CallerObservation{Outcome: wire.CallerOutcomeUnavailable, PID: -1, Attributes: []wire.CallerAttribute{}}
	if peer == nil {
		return refused
	}
	subject, err := identity.SubjectOf(peer, identity.Need{User: listen.Program.User})
	if err != nil {
		return refused
	}
	program, err := peer.Path.AtLeast(listen.Program.Path)
	if err != nil {
		return refused
	}
	process, err := peer.Process.AtLeast(listen.Program.Process)
	if err != nil {
		return refused
	}
	account := subject.Account
	limits, err := identity.CeilingFor(identity.Transport(peer.Transport))
	if err != nil {
		return refused
	}
	best := []identity.Proof{limits.Best.User, limits.Best.Process, limits.Best.Path, limits.Best.Package, limits.Best.Code}
	proofs := []identity.Proof{peer.User.Proof(), peer.Process.Proof(), peer.Path.Proof(), peer.Package.Proof(), peer.Code.Proof()}
	attributes := make([]wire.CallerAttribute, 0, len(proofs))
	for i, name := range []string{"user", "process", "path", "package", "code"} {
		attributes = append(attributes, wire.CallerAttribute{Attribute: name, Proof: proofs[i].String(), Ceiling: best[i].String()})
	}
	return wire.CallerObservation{Outcome: wire.CallerOutcomeObserved, Mechanism: "identity/" + runtime.GOOS,
		Account: account, Program: program, PID: int64(process.PID), Attributes: attributes,
		Platform: limits.Platform, Transport: limits.Transport, Bindable: limits.Bindable, Stronger: limits.Stronger}
}

type callerEcho struct{ call *listen.FramedCall }

// Observe rechecks the binding before echoing it.
func (c callerEcho) Observe() (wire.CallerObservation, error) {
	peer, err := c.call.Peer()
	if err != nil {
		return ObserveCaller(nil), nil
	}
	return ObserveCaller(peer), nil
}
