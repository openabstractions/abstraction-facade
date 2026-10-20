package client

import (
	"context"
	"errors"
	"net"
	"testing"

	registration "github.com/openabstractions/abstraction-facade/go/abstraction/facade/registration"
	"github.com/openabstractions/abstraction-identity/listen"
)

func TestRegistryV3CancelledOperationsNeverDial(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dials := 0
	r := &RegistryV3{transport: listen.FrameClient{Dialer: func(context.Context, string) (net.Conn, error) { dials++; return nil, errors.New("unexpected dial") }}}
	checks := []func() error{
		func() error { _, err := r.Registrations(ctx, "", 1); return err },
		func() error { _, err := r.Register(ctx, registration.RegistrationSpec{}); return err },
		func() error { _, err := r.Replace(ctx, "r1", registration.RegistrationSpec{}); return err },
		func() error { _, err := r.Remove(ctx, "r1", registration.FacetReference{}); return err },
		func() error { _, err := r.SetEnabled(ctx, "r1", registration.FacetReference{}, false); return err },
		func() error { _, err := r.Observe(ctx, "", 0); return err },
	}
	for _, check := range checks {
		if err := check(); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled operation: %v", err)
		}
	}
	if dials != 0 {
		t.Fatalf("canceled directory operations dialed %d times", dials)
	}
}
