package client

import (
	"bytes"
	"context"
	"sync"
	"testing"
	"time"

	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
)

// windowHandler serves a result slowly, one short chunk included, and
// records how many reads were in flight at once.
type windowHandler struct {
	operationHandler
	body     []byte
	short    int64
	mu       sync.Mutex
	inFlight int
	most     int
}

func (h *windowHandler) ReadResult(id api.RequestIdentity, offset, limit int64) (api.ResultRead, error) {
	h.mu.Lock()
	h.inFlight++
	h.most = max(h.most, h.inFlight)
	h.mu.Unlock()
	time.Sleep(2 * time.Millisecond)
	h.mu.Lock()
	h.inFlight--
	h.mu.Unlock()
	total := int64(len(h.body))
	end := min(offset+limit, total)
	if offset == h.short {
		end = offset + 1000
	}
	r := chunk(id)
	r.Chunk.Offset, r.Chunk.Total, r.Chunk.Data, r.Chunk.EOF = offset, total, h.body[offset:end], end == total
	return r, nil
}

// directTransport dispatches each frame on the caller's goroutine, so
// concurrent calls reach the handler concurrently.
type directTransport struct {
	dispatcher api.OperationControlDispatcher
}

func (t *directTransport) ExchangeFrameContext(ctx context.Context, frame []byte) ([]byte, error) {
	return t.dispatcher.ExchangeFrame(frame)
}

// CopyResult keeps several ReadResult calls in flight after the first chunk
// and writes the chunks in order; a short chunk moves the later offsets.
// One call at a time copied a 144 MB result in 23 s (2026-11-11).
func TestCopyResultReadsAheadInOrder(t *testing.T) {
	id := api.RequestIdentity{Key: "key", HistoryEpoch: "epoch"}
	c, _, _ := jobsFixture(t)
	body := make([]byte, 20*resultChunk+100)
	for i := range body {
		body[i] = byte(i*31 + i>>16)
	}
	h := &windowHandler{body: body, short: 3 * resultChunk}
	c.transport = &directTransport{dispatcher: api.OperationControlDispatcher{Handler: h}}
	var out bytes.Buffer
	n, err := c.CopyResult(context.Background(), id, &out)
	if err != nil || n != int64(len(body)) || !bytes.Equal(out.Bytes(), body) {
		t.Fatalf("copied %d bytes, err %v; equal %v", n, err, bytes.Equal(out.Bytes(), body))
	}
	if h.most < 2 || h.most > resultWindow {
		t.Fatalf("%d reads were in flight at once, want 2..%d", h.most, resultWindow)
	}
}
