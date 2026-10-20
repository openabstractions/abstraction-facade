//go:build linux && !android

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// OS operations stay at the existing installed-bootstrap owner. Tests replace
// the operations, then exercise this same validation and dispatch body.
type linuxActivationEnv struct {
	uid, euid     func() int
	selectCurrent func(context.Context) (Selection, error)
	stat          func(string) (os.FileInfo, error)
	run           func(context.Context, string, ...string) (string, int, error)
	now           func() time.Time
}

func activateInstalled(ctx context.Context, selection Selection) error {
	return activateLinuxWith(ctx, selection, linuxActivationEnv{
		uid: os.Getuid, euid: os.Geteuid, selectCurrent: selectInstalled,
		stat: os.Stat, run: runLinuxActivationCommand, now: time.Now,
	})
}

func activateLinuxWith(ctx context.Context, selection Selection, env linuxActivationEnv) error {
	// Fix a default once, before metadata reads; explicit callers keep their
	// original deadline. Metadata and child readiness consume this same budget.
	cancel := func() {}
	if _, bounded := ctx.Deadline(); !bounded {
		ctx, cancel = context.WithTimeout(ctx, DefaultActivationBudget)
	}
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	uid := env.euid()
	if uid <= 0 || env.uid() != uid || selection.EndpointFromEnvironment || selection.Server.Process != nil {
		return fmt.Errorf("%w: current unelevated account and installed selection required", ErrActivationRefused)
	}
	current, err := env.selectCurrent(ctx)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if current.EndpointFromEnvironment || current.Server.Process != nil ||
		selection.Server.Principal.Kind != "posix" || selection.Server.Principal.UID != uid ||
		selection.Server.Principal != current.Server.Principal || selection.Server.Program != current.Server.Program ||
		(selection.Endpoint != "" && selection.Endpoint != current.Endpoint) {
		return fmt.Errorf("%w: selected runtime no longer matches the current user unit", ErrActivationRefused)
	}
	program := current.Server.Program
	if !filepath.IsAbs(program) || filepath.Clean(program) != program || filepath.Base(program) != "openabstractions" {
		return fmt.Errorf("%w: selected unit names no canonical openabstractions executable", ErrActivationRefused)
	}
	info, err := env.stat(program)
	if err != nil {
		return fmt.Errorf("%w: installed executable: %v", ErrNoTrustedInstallation, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: installed executable is not a regular file", ErrNoTrustedInstallation)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if env.uid() != uid || env.euid() != uid {
		return fmt.Errorf("%w: caller account changed during selection", ErrActivationRefused)
	}
	output, code, err := env.run(ctx, program, "start", "--timeout", activationTimeout(ctx, env.now()).String())
	if cause := ctx.Err(); cause != nil {
		return cause
	}
	if err != nil {
		return fmt.Errorf("bootstrap: run selected runtime start: %w", err)
	}
	detail := strings.Join(strings.Fields(output), " ")
	switch code {
	case 0:
		return nil
	case 3:
		return fmt.Errorf("%w: %s", ErrUpgradeInProgress, detail)
	case 4:
		return fmt.Errorf("%w: %s", ErrActivationRefused, detail)
	}
	return fmt.Errorf("bootstrap: selected runtime start exited %d: %s", code, detail)
}

func runLinuxActivationCommand(ctx context.Context, program string, args ...string) (string, int, error) {
	output, err := statusCommand(ctx, program, args...)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return output, exit.ExitCode(), nil
	}
	return output, 0, err
}
