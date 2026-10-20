package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	wire "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"

	"github.com/openabstractions/abstraction-facade/go-core/childproc"
)

// ObserveInstalled reads current-user installation/supervision evidence. It
// performs no activation. Running supervision never establishes capability
// readiness; callers combine this with the facade's service observations.
func ObserveInstalled(ctx context.Context) wire.BootstrapObservation {
	return observeInstalledForCaller(ctx, testing.Testing(), os.Getenv(allowInstalledRuntimeInTests), observeInstalled)
}

func observeInstalledForCaller(ctx context.Context, testBinary bool, optIn string, observe func(context.Context) wire.BootstrapObservation) wire.BootstrapObservation {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return statusEvidence(wire.BootstrapStateUnknown, err.Error())
	}
	if err := installedRuntimeTestPermission(testBinary, optIn); err != nil {
		return statusEvidence(wire.BootstrapStateUnknown, err.Error())
	}
	return observe(ctx)
}

func statusEvidence(state wire.BootstrapState, detail string) wire.BootstrapObservation {
	return wire.BootstrapObservation{State: state, Detail: detail}
}

type boundedStatusOutput struct{ bytes.Buffer }

func (b *boundedStatusOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 64<<10 {
		return 0, errors.New("supervisor observation output limit exceeded")
	}
	return b.Buffer.Write(p)
}

func statusCommand(ctx context.Context, path string, args ...string) (string, error) {
	cmd := childproc.Hidden(exec.CommandContext(ctx, path, args...))
	cmd.WaitDelay = 100 * time.Millisecond
	var output boundedStatusOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return output.String(), err
}
