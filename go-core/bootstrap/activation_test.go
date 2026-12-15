package bootstrap

import (
	"context"
	"errors"
	"testing"
)

// An endpoint ABSTRACTION_RUNTIME_ENDPOINT named belongs to another runtime;
// activation starts nothing for it on any platform.
func TestActivationRefusesAnEnvironmentNamedEndpoint(t *testing.T) {
	started := false
	err := activateInstalledForCaller(context.Background(), Selection{EndpointFromEnvironment: true}, false, "",
		func(context.Context, Selection) error { started = true; return nil })
	if !errors.Is(err, ErrActivationRefused) || started {
		t.Fatalf("environment endpoint: %v started=%v", err, started)
	}
}
