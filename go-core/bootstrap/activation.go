package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// ErrUpgradeInProgress is an activation refused because an installer is
// replacing the selected installation. `openabstractions start` reports it with
// exit status 1 and a record naming the upgrade exclusion; activation is
// possible again when the installation finishes.
var ErrUpgradeInProgress = errors.New("bootstrap: an upgrade of the installed runtime is in progress")

// ErrRemovalInProgress is returned, wrapped together with
// ErrUpgradeInProgress, while an installer removes the installed runtime.
var ErrRemovalInProgress = errors.New("bootstrap: an installer is removing the installed runtime")

// ErrActivationRefused is an activation this process may not perform, such as
// one requested from an elevated token. Nothing is launched.
var ErrActivationRefused = errors.New("bootstrap: runtime activation refused")

// ErrActivationUnsupported is returned where installed runtimes are activated
// by the platform's own service manager and not by the SDK.
var ErrActivationUnsupported = errors.New("bootstrap: on-demand runtime activation is not implemented on this platform")

// DefaultActivationBudget bounds an activation whose caller set no deadline.
// It is `openabstractions start`'s own default.
const DefaultActivationBudget = 20 * time.Second

// ActivateInstalled starts the selected installation's runtime once, through
// its platform supervisor. It performs no installation and selects nothing: the Selection
// comes from SelectInstalled, so a machine with no installation never reaches
// it. On Windows it refuses an elevated caller without launching anything and
// reports an installer upgrade as ErrUpgradeInProgress. Linux revalidates the
// current user's selected unit/executable and runs its own start command within
// the same budget; it never enables a login unit. macOS revalidates the
// selected LaunchAgent and asks launchd to kickstart it without replacing an
// already-running process. Ordinary macOS discovery connects to the declared
// Mach service and leaves on-demand activation to launchd; callers use this
// function only when they explicitly want a kickstart. A selection whose
// endpoint ABSTRACTION_RUNTIME_ENDPOINT named is refused on every platform.
// On Windows the program must carry OA's trusted signature, a listed
// development key's signature, or be an unsigned image in an
// administrator-owned folder. Other platforms return
// ErrActivationUnsupported.
func ActivateInstalled(ctx context.Context, selection Selection) error {
	return activateInstalledForCaller(ctx, selection, testing.Testing(), os.Getenv(allowInstalledRuntimeInTests), activateInstalled)
}

func activateInstalledForCaller(ctx context.Context, selection Selection, testBinary bool, optIn string, activate func(context.Context, Selection) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := installedRuntimeTestPermission(testBinary, optIn); err != nil {
		return err
	}
	if selection.EndpointFromEnvironment {
		return fmt.Errorf("%w: %s names another runtime's endpoint, and no installed runtime starts for it", ErrActivationRefused, RuntimeEndpointVariable)
	}
	return activate(ctx, selection)
}

// startUpgradeRecord is what `openabstractions start` prints when an installer
// holds the upgrade exclusion of its installation.
const startUpgradeRecord = "an upgrade of this installation is in progress"

// startRemovalClause is what start adds to startUpgradeRecord for a removal.
const startRemovalClause = "the installer is removing this installation"

// Exit statuses of `openabstractions start` from the binary's one table
// (serve/CONTRACT.md RUN-E2).
const (
	startNotNow  = 1 // not now: the upgrade exclusion when the record names it
	startRefused = 3 // refused: the caller sees a packaged app's private AppData
)

// startOutcome maps `openabstractions start`'s exit status and its bounded
// output onto the activation's error. A 0.8 runtime's start exits 3 for the
// upgrade exclusion; this reads that as ErrActivationRefused.
func startOutcome(code int, detail, program string) error {
	switch {
	case code == 0:
		return nil
	case code == startNotNow && strings.Contains(detail, startUpgradeRecord) && strings.Contains(detail, startRemovalClause):
		return fmt.Errorf("%w: %w: %s", ErrRemovalInProgress, ErrUpgradeInProgress, detail)
	case code == startNotNow && strings.Contains(detail, startUpgradeRecord):
		return fmt.Errorf("%w: %s", ErrUpgradeInProgress, detail)
	case code == startRefused:
		return fmt.Errorf("%w: %s", ErrActivationRefused, detail)
	}
	return fmt.Errorf("bootstrap: %s start exited %d: %s", program, code, detail)
}

// activationTimeout is the `start --timeout` for ctx: its remaining time, or
// the default without a deadline.
func activationTimeout(ctx context.Context, now time.Time) time.Duration {
	deadline, ok := ctx.Deadline()
	if !ok {
		return DefaultActivationBudget
	}
	remaining := deadline.Sub(now).Truncate(time.Millisecond)
	if remaining < time.Millisecond {
		return time.Millisecond
	}
	return remaining
}
