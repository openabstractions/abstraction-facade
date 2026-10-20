package client

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
)

// The caller of a resolved client supplies each call's budget.
func TestGeneratedResolverLeavesTimeoutToCaller(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("a successful Program-bound connection remains unproven on Darwin")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, c := range []struct {
		contract string
		resolve  func(*Machine) (any, error)
	}{
		{ApplicationsV2Contract, func(m *Machine) (any, error) { return m.ResolveApplicationsV2(ctx, Requirements{}) }},
		{ApplicationsOperatorContract, func(m *Machine) (any, error) { return m.ResolveApplicationsOperator(ctx, Requirements{}) }},
	} {
		capability, _, _ := strings.Cut(c.contract, "/")
		endpoint := servedReference(t, ctx, wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: capability, Contract: c.contract,
			Scope: wire.ScopeLocal, Transport: "oa-framed-local@1", Endpoint: "provider-endpoint",
		})
		client, err := c.resolve(New(endpoint))
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprintf("%+v", client); !strings.Contains(got, "Timeout:0 ") {
			t.Errorf("%s: resolver supplied a timeout: %s", c.contract, got)
		}
	}
}

type recordingTransport struct {
	frames int
	ctx    context.Context
}

func (r *recordingTransport) ExchangeFrame([]byte) ([]byte, error) {
	r.frames++
	return nil, errors.New("plain")
}
func (r *recordingTransport) ExchangeFrameContext(ctx context.Context, _ []byte) ([]byte, error) {
	r.frames++
	r.ctx = ctx
	return nil, errors.New("sent")
}

// A client from WithContext with a cancelled context returns the context's
// error and sends no frame; a live context reaches ExchangeFrameContext.
func TestGeneratedClientWithContext(t *testing.T) {
	transport := &recordingTransport{}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := wire.NewRegistryClient(transport).WithContext(cancelled).Declarations(); !errors.Is(err, context.Canceled) || transport.frames != 0 {
		t.Fatalf("cancelled: err %v, %d frames", err, transport.frames)
	}
	deadline, stop := context.WithTimeout(context.Background(), time.Minute)
	defer stop()
	if _, err := wire.NewRegistryClient(transport).WithContext(deadline).Declarations(); err == nil || transport.frames != 1 || transport.ctx != deadline {
		t.Fatalf("live: err %v, %d frames, context %v", err, transport.frames, transport.ctx)
	}
	if _, ok := transport.ctx.Deadline(); !ok {
		t.Fatal("the deadline did not reach ExchangeFrameContext")
	}
}
