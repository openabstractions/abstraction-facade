//go:build windows || linux

package client

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"github.com/openabstractions/abstraction-identity/listen"
)

type machineResponseResolver struct{ provider string }

var namedClientEndpoints atomic.Uint64

func (r machineResponseResolver) Resolve(q wire.ResolveRequest) (wire.ResolveResult, error) {
	return wire.ResolveResult{Status: wire.ResolutionStatusResolved, Reference: &wire.ServiceReference{Provider: r.provider, Capability: q.Capability, Contract: q.Contracts[0], Guarantees: q.Guarantees, Scope: wire.ScopeRemote, Transport: "oa-framed-local@1", Endpoint: "must-not-dial"}}, nil
}
func (r machineResponseResolver) ResolveOnMachine(q wire.ResolveRequest, _ string) (wire.ResolveResult, error) {
	return r.Resolve(q)
}

func TestNamedMachineRejectsAnotherProviderBeforeBinding(t *testing.T) {
	for _, test := range []struct {
		name, selected, returned string
		valid                    bool
	}{
		{"wrong-remote", "machine-b", "machine-a", false},
		{"matching-remote", "machine-b", "machine-b", true},
		{"empty-preserves-resolve", "", "machine-a", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			endpoint := listen.Endpoint(fmt.Sprintf("named-client-%d-%d", os.Getpid(), namedClientEndpoints.Add(1)))
			listener, err := listen.Listen(endpoint)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			done := make(chan error, 1)
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					done <- err
					return
				}
				defer conn.Close()
				call, err := listen.ReceiveFramed(ctx, conn, listen.Program, 1<<20)
				if err != nil {
					done <- err
					return
				}
				defer call.Close()
				reply, err := (&wire.ResolverDispatcher{Handler: machineResponseResolver{test.returned}}).ExchangeFrame(call.Frame)
				if err == nil {
					err = call.Reply(reply)
				}
				done <- err
			}()
			bindings := 0
			machine := NewUnverified(endpoint).WithProviderTrust(func(context.Context, wire.ServiceReference) (listen.ServerExpectation, error) {
				bindings++
				return listen.ServerExpectation{}, nil
			})
			binding, err := machine.ResolveServiceOnMachine(ctx, "fixture/read@1", Requirements{}, test.selected)
			if test.valid {
				if err != nil || bindings != 1 || binding.Reference().Provider != test.returned {
					t.Fatalf("matching binding: %+v err=%v BindLocal calls=%d", binding.Reference(), err, bindings)
				}
			} else if err == nil || bindings != 0 || binding.Transport().Endpoint != "" {
				t.Fatalf("wrong peer reached binding: %+v err=%v BindLocal calls=%d", binding.Reference(), err, bindings)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}
