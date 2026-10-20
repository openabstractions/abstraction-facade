package runtime

import (
	"context"
	"sync"
)

// Each possible validation error from resolution.New fits in this queue.
// Further distinct errors are counted rather than growing the queue.
const providerDiagnosticCapacity = 3

type providerDiagnostics struct {
	mu                              sync.Mutex
	pending                         []error
	ready                           chan struct{}
	sealed                          bool
	coalesced, saturated, discarded uint64
}

func (q *providerDiagnostics) submit(err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.sealed {
		q.discarded++
		return
	}
	for _, pending := range q.pending {
		if pending.Error() == err.Error() {
			q.coalesced++
			return
		}
	}
	if len(q.pending) == providerDiagnosticCapacity {
		q.saturated++
		return
	}
	q.pending = append(q.pending, err)
	q.signalLocked()
}

func (q *providerDiagnostics) signalLocked() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *providerDiagnostics) take() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.sealed || len(q.pending) == 0 {
		return nil
	}
	err := q.pending[0]
	n := copy(q.pending, q.pending[1:])
	q.pending[n] = nil
	q.pending = q.pending[:n]
	if n != 0 {
		q.signalLocked()
	}
	return err
}

func (q *providerDiagnostics) seal() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.sealed = true
	q.discarded += uint64(len(q.pending))
	q.pending = nil
}

// The Serve control stack owns diagnostic callbacks. The resolver can still
// stop the Host while one callback is running, and Close never joins that
// callback. Serve joins the resolver and the service workers before returning.
func (h *Host) serveWithProviderDiagnostics(caller context.Context, workers *sync.WaitGroup) error {
	q := h.providerDiagnostics
	resolverDone := make(chan struct{})
	var resolverErr error
	go func() {
		defer close(resolverDone)
		resolverErr = h.resolver.Serve(caller)
		h.Close()
	}()
	defer func() {
		h.Close()
		<-resolverDone
		workers.Wait()
	}()
	for {
		select {
		case <-resolverDone:
			return resolverErr
		case <-q.ready:
			if err := q.take(); err != nil {
				h.onError(err)
			}
		}
	}
}
