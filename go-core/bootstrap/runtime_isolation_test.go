package bootstrap

import (
	"context"
	"errors"
	"strings"
	"testing"

	wire "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"
)

func TestInstalledActivationAndObservationRefuseTestBinary(t *testing.T) {
	t.Setenv(allowInstalledRuntimeInTests, "")
	if err := ActivateInstalled(context.Background(), Selection{}); !errors.Is(err, ErrNoTrustedInstallation) {
		t.Fatalf("default test activation: %v", err)
	}
	observation := ObserveInstalled(context.Background())
	if observation.State != wire.BootstrapStateUnknown || !strings.Contains(observation.Detail, ErrNoTrustedInstallation.Error()) {
		t.Fatalf("default test observation: %+v", observation)
	}
}

func TestInstalledActivationAndObservationCallerPolicy(t *testing.T) {
	for _, row := range []struct {
		name       string
		testBinary bool
		optIn      string
		calls      int
	}{
		{"default", true, "", 0},
		{"truthy-refused", true, "true", 0},
		{"explicit-live", true, "1", 1},
		{"production", false, "", 1},
		{"production-env", false, "0", 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			activations, observations := 0, 0
			failure := errors.New("fixture activation failure")
			err := activateInstalledForCaller(context.Background(), Selection{Endpoint: "fixture"}, row.testBinary, row.optIn,
				func(_ context.Context, selection Selection) error {
					activations++
					if selection.Endpoint != "fixture" {
						t.Error("selection changed")
					}
					return failure
				})
			observation := observeInstalledForCaller(context.Background(), row.testBinary, row.optIn,
				func(context.Context) wire.BootstrapObservation {
					observations++
					return statusEvidence(wire.BootstrapStateUnknown, "fixture observation")
				})
			if activations != row.calls || observations != row.calls {
				t.Fatalf("native activation=%d observation=%d, want %d each", activations, observations, row.calls)
			}
			if row.calls == 0 {
				if !errors.Is(err, ErrNoTrustedInstallation) || observation.State != wire.BootstrapStateUnknown || !strings.Contains(observation.Detail, ErrNoTrustedInstallation.Error()) {
					t.Fatalf("refusal: %v %+v", err, observation)
				}
			} else if !errors.Is(err, failure) || observation.Detail != "fixture observation" {
				t.Fatalf("admitted native result changed: %v %+v", err, observation)
			}
		})
	}
}

func TestInstalledActivationAndObservationPreserveCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, optIn := range []string{"", "1"} {
		if err := activateInstalledForCaller(ctx, Selection{}, true, optIn, func(context.Context, Selection) error {
			t.Fatal("cancelled activation reached native boundary")
			return nil
		}); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		observation := observeInstalledForCaller(ctx, true, optIn, func(context.Context) wire.BootstrapObservation {
			t.Fatal("cancelled observation reached native boundary")
			return wire.BootstrapObservation{}
		})
		if observation.State != wire.BootstrapStateUnknown || observation.Detail != context.Canceled.Error() {
			t.Fatal(observation)
		}
	}
}
