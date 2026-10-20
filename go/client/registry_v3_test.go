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
	r := registration.NewRegistryV3Client(listen.FrameClient{Dialer: func(context.Context, string) (net.Conn, error) { dials++; return nil, errors.New("unexpected dial") }}).WithContext(ctx)
	// Calls with valid arguments return the context's error; the others are
	// refused while encoding. Neither kind dials.
	for _, check := range []func() error{
		func() error { _, err := r.Registrations("", 1); return err },
		func() error { _, err := r.Observe("", 0); return err },
	} {
		if err := check(); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled operation: %v", err)
		}
	}
	for _, check := range []func() error{
		func() error { _, err := r.Register(registration.RegistrationSpec{}); return err },
		func() error { _, err := r.Replace("r1", registration.RegistrationSpec{}); return err },
		func() error { _, err := r.Remove("r1", registration.FacetReference{}); return err },
		func() error { _, err := r.SetEnabled("r1", registration.FacetReference{}, false); return err },
	} {
		if err := check(); err == nil {
			t.Fatal("canceled operation succeeded")
		}
	}
	if dials != 0 {
		t.Fatalf("canceled directory operations dialed %d times", dials)
	}
}
