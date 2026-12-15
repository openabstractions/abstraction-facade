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

// A start refused for a removal is both a removal and an upgrade; the older
// upgrade-only text stays an upgrade alone.
func TestRemovalStartIsAlsoAnUpgrade(t *testing.T) {
	removal := startOutcome(startNotNow, "openabstractions: an upgrade of this installation is in progress; the installer is removing this installation: C:\\OA", "openabstractions")
	if !errors.Is(removal, ErrRemovalInProgress) || !errors.Is(removal, ErrUpgradeInProgress) {
		t.Fatalf("removal start = %v", removal)
	}
	update := startOutcome(startNotNow, "openabstractions: an upgrade of this installation is in progress: C:\\OA", "openabstractions")
	if errors.Is(update, ErrRemovalInProgress) || !errors.Is(update, ErrUpgradeInProgress) {
		t.Fatalf("update start = %v", update)
	}
}
