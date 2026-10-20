//go:build linux && !android

package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
)

func linuxActivationFixture(t *testing.T) (Selection, linuxActivationEnv, *[][]string) {
	t.Helper()
	program := filepath.Join(t.TempDir(), "openabstractions")
	if err := os.WriteFile(program, []byte("inert regular file"), 0600); err != nil {
		t.Fatal(err)
	}
	selected := Selection{Endpoint: filepath.Join(t.TempDir(), "runtime.sock"), Server: listen.ServerExpectation{Program: program, Principal: identity.User{Kind: "posix", UID: 1001, GID: -1}}}
	runs := &[][]string{}
	env := linuxActivationEnv{uid: func() int { return 1001 }, euid: func() int { return 1001 }, stat: os.Stat, now: time.Now,
		selectCurrent: func(context.Context) (Selection, error) { return selected, nil },
		run: func(_ context.Context, program string, args ...string) (string, int, error) {
			*runs = append(*runs, append([]string{program}, args...))
			return "", 0, nil
		}}
	return selected, env, runs
}

func TestLinuxActivationUsesSelectedStartAndOneDeadline(t *testing.T) {
	selected, env, runs := linuxActivationFixture(t)
	now := time.Now()
	deadline := now.Add(30 * time.Second)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	env.now = func() time.Time { return now }
	env.selectCurrent = func(received context.Context) (Selection, error) {
		if end, _ := received.Deadline(); end != deadline {
			t.Fatal("metadata got another budget")
		}
		return selected, nil
	}
	env.run = func(received context.Context, program string, args ...string) (string, int, error) {
		if end, _ := received.Deadline(); end != deadline {
			t.Fatal("start got another budget")
		}
		*runs = append(*runs, append([]string{program}, args...))
		return "", 0, nil
	}
	if err := activateLinuxWith(ctx, selected, env); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*runs, [][]string{{selected.Server.Program, "start", "--timeout", "30s"}}) {
		t.Fatalf("runs: %v", *runs)
	}
	// The facade currently carries the independently selected server alone.
	serverOnly := selected
	serverOnly.Endpoint = ""
	if err := activateLinuxWith(ctx, serverOnly, env); err != nil {
		t.Fatal(err)
	}
	if len(*runs) != 2 {
		t.Fatal("server-only selected identity did not reach owner")
	}
}

func TestLinuxActivationBoundsItsDefaultBeforeMetadata(t *testing.T) {
	selected, env, _ := linuxActivationFixture(t)
	var end time.Time
	env.selectCurrent = func(ctx context.Context) (Selection, error) {
		var ok bool
		end, ok = ctx.Deadline()
		if !ok {
			t.Fatal("unbounded metadata")
		}
		return selected, nil
	}
	env.now = func() time.Time { return end.Add(-DefaultActivationBudget) }
	env.run = func(ctx context.Context, _ string, args ...string) (string, int, error) {
		if got, _ := ctx.Deadline(); got != end || args[2] != "20s" {
			t.Fatalf("default budget changed: %v %v", got, args)
		}
		return "", 0, nil
	}
	if err := activateLinuxWith(context.Background(), selected, env); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxActivationRefusesForeignOrUnusableSelection(t *testing.T) {
	for _, name := range []string{"root", "changed uid", "environment", "current environment", "foreign program", "foreign account", "foreign endpoint", "process selection", "missing registration", "missing file", "directory", "wrong executable name"} {
		t.Run(name, func(t *testing.T) {
			selected, env, runs := linuxActivationFixture(t)
			current := selected
			switch name {
			case "root":
				env.euid = func() int { return 0 }
			case "changed uid":
				env.uid = func() int { return 1002 }
			case "environment":
				selected.EndpointFromEnvironment = true
			case "current environment":
				current.EndpointFromEnvironment = true
			case "foreign program":
				current.Server.Program = filepath.Join(t.TempDir(), "openabstractions")
			case "foreign account":
				current.Server.Principal.UID = 1002
			case "foreign endpoint":
				selected.Endpoint = filepath.Join(t.TempDir(), "other.sock")
			case "process selection":
				selected.Server.Process = &identity.Process{}
			case "missing registration":
				env.selectCurrent = func(context.Context) (Selection, error) { return Selection{}, ErrNoTrustedInstallation }
			case "missing file":
				if err := os.Remove(selected.Server.Program); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Remove(selected.Server.Program); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(selected.Server.Program, 0700); err != nil {
					t.Fatal(err)
				}
			case "wrong executable name":
				selected.Server.Program = filepath.Join(t.TempDir(), "other")
				current = selected
			}
			if name != "missing registration" {
				env.selectCurrent = func(context.Context) (Selection, error) { return current, nil }
			}
			if err := activateLinuxWith(context.Background(), selected, env); err == nil || len(*runs) != 0 {
				t.Fatalf("%s: err=%v runs=%v", name, err, *runs)
			}
		})
	}
}

func TestLinuxActivationPreservesStartOutcomesAndCancellation(t *testing.T) {
	t.Run("account changed during metadata", func(t *testing.T) {
		selected, env, runs := linuxActivationFixture(t)
		uid := 1001
		env.uid = func() int { return uid }
		env.euid = env.uid
		env.selectCurrent = func(context.Context) (Selection, error) { uid = 1002; return selected, nil }
		if err := activateLinuxWith(context.Background(), selected, env); !errors.Is(err, ErrActivationRefused) || len(*runs) != 0 {
			t.Fatalf("changed account: %v", err)
		}
	})
	for _, c := range []struct {
		code   int
		output string
		want   error
	}{{0, "", nil}, {1, "openabstractions: " + startUpgradeRecord, ErrUpgradeInProgress}, {3, "bounded start output", ErrActivationRefused}, {1, "bounded start output", nil}, {5, "bounded start output", nil}} {
		selected, env, _ := linuxActivationFixture(t)
		env.run = func(context.Context, string, ...string) (string, int, error) {
			return c.output, c.code, nil
		}
		err := activateLinuxWith(context.Background(), selected, env)
		typed := errors.Is(err, ErrUpgradeInProgress) || errors.Is(err, ErrActivationRefused)
		if c.code == 0 && err != nil || c.want != nil && !errors.Is(err, c.want) || c.code != 0 && c.want == nil && (err == nil || typed) {
			t.Fatalf("exit %d %q: %v", c.code, c.output, err)
		}
	}
	for _, at := range []string{"before", "metadata", "start"} {
		selected, env, runs := linuxActivationFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		switch at {
		case "before":
			cancel()
		case "metadata":
			env.selectCurrent = func(context.Context) (Selection, error) { cancel(); return selected, nil }
		case "start":
			env.run = func(context.Context, string, ...string) (string, int, error) { cancel(); return "", 0, nil }
		}
		err := activateLinuxWith(ctx, selected, env)
		cancel()
		if !errors.Is(err, context.Canceled) || len(*runs) != 0 {
			t.Fatalf("cancel %s: %v runs=%v", at, err, *runs)
		}
	}
	selected, env, runs := linuxActivationFixture(t)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if err := activateLinuxWith(ctx, selected, env); !errors.Is(err, context.DeadlineExceeded) || len(*runs) != 0 {
		t.Fatalf("expired: %v", err)
	}
}
