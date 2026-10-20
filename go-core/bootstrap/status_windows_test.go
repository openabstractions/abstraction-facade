package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestSupervisorNameUsesUserManagerContext(t *testing.T) {
	// Only the exact current token/session key and derived service are read.
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	var session uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf(`SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon\VolatileUserMgrKey\%d\%s`, session, user.User.Sid.String())
	value, readErr := readUserManagerContext(path)
	got, gotErr := SupervisorName()
	if readErr != nil {
		matches := errors.Is(gotErr, readErr)
		if errors.Is(readErr, os.ErrNotExist) {
			matches = gotErr == os.ErrNotExist
		}
		if got != "" || !matches {
			t.Fatalf("context read error changed: %q, %v; native error %v", got, gotErr, readErr)
		}
		return
	}
	want := fmt.Sprintf("OpenAbstractionsSupervisor_%x", value)
	kind, queryErr := supervisorInstanceType(want)
	if queryErr != nil && !errors.Is(queryErr, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		if got != "" || !errors.Is(gotErr, queryErr) {
			t.Fatalf("service read error changed: %q, %v; native error %v", got, gotErr, queryErr)
		}
		return
	}
	if queryErr == nil && kind&0x80 == 0 {
		if got != "" || gotErr == nil {
			t.Fatal("selected a native service without the instance bit", got, gotErr)
		}
		return
	}
	if gotErr != nil || got != want {
		t.Fatalf("SupervisorName() = %q, %v; native User Manager context requires %q", got, gotErr, want)
	}
}

func TestSupervisorContextSelectionRefusesUnprovedInstances(t *testing.T) {
	sid, err := windows.StringToSid("S-1-5-21-1-2-3-1003")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"instance", "missing-service", "missing-context", "denied-context", "malformed-context", "zero-context", "denied-query", "missing-like-query", "template", "ordinary-service"} {
		t.Run(mode, func(t *testing.T) {
			queries := 0
			name, err := supervisorNameForContext(9, sid, func(path string) (uint64, error) {
				if path != `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon\VolatileUserMgrKey\9\S-1-5-21-1-2-3-1003` {
					t.Fatal("foreign session/account context", path)
				}
				switch mode {
				case "missing-context":
					return 0, registry.ErrNotExist
				case "denied-context":
					return 0, windows.ERROR_ACCESS_DENIED
				case "malformed-context":
					return 0, registry.ErrUnexpectedType
				case "zero-context":
					return 0, nil
				}
				return 0x2965af, nil
			}, func(name string) (uint32, error) {
				queries++
				if name != "OpenAbstractionsSupervisor_2965af" {
					t.Fatal("guessed token suffix", name)
				}
				switch mode {
				case "missing-service":
					return 0, windows.ERROR_SERVICE_DOES_NOT_EXIST
				case "denied-query":
					return 0, windows.ERROR_ACCESS_DENIED
				case "missing-like-query":
					return 0, windows.ERROR_FILE_NOT_FOUND
				case "template":
					return 0x50, nil
				case "ordinary-service":
					return 0x10, nil
				}
				return 0xd0, nil
			})
			if mode == "instance" || mode == "missing-service" {
				if err != nil || name != "OpenAbstractionsSupervisor_2965af" || queries != 1 {
					t.Fatal(name, err, queries)
				}
			} else {
				if err == nil || name != "" {
					t.Fatal("unproved instance admitted", name, err)
				}
				if mode == "missing-context" && err != os.ErrNotExist {
					t.Fatal("missing context category lost", err)
				}
				if mode != "missing-context" && err == os.ErrNotExist {
					t.Fatal("refusal became absence", mode, err)
				}
				if strings.Contains(mode, "context") && queries != 0 {
					t.Fatal("queried after a failed context read")
				}
			}
		})
	}
}

func TestWindowsSupervisorEvidence(t *testing.T) {
	for _, test := range []struct {
		output, state string
		err           error
	}{
		{"STATE : 2 START_PENDING", "starting", nil},
		{"STATE : 4 RUNNING", "running", nil},
		{"STATE : 1 STOPPED", "installed", nil},
		{"garbled", "unknown", nil},
		{"STATE : 4 RUNNING\nSTATE : 1 STOPPED", "unknown", nil},
		{"", "unknown", errors.New("access denied")},
	} {
		got := observeWindows(context.Background(), "own-session", "sc", func(_ context.Context, path string, args ...string) (string, error) {
			if path != "sc" || len(args) != 2 || args[0] != "query" || args[1] != "own-session" {
				t.Fatal(path, args)
			}
			return test.output, test.err
		}, func() (string, error) { t.Fatal("unexpected fallback"); return "", nil }, os.Stat)
		if got.State.String() != test.state {
			t.Fatal(got, test.state)
		}
	}
}

func TestMissingSessionServiceDoesNotInventUninstalled(t *testing.T) {
	t.Setenv("OA_BOOTSTRAP_STATUS_HELPER", "absent-service")
	missing := exec.Command(os.Args[0], "-test.run=^TestStatusHelperProcess$").Run()
	var exit *exec.ExitError
	if !errors.As(missing, &exit) || exit.ExitCode() != 1060 {
		t.Fatal(missing)
	}
	dir := t.TempDir()
	probe := func() string {
		return observeWindows(context.Background(), "own-session", "sc", func(context.Context, string, ...string) (string, error) { return "", missing }, func() (string, error) { return filepath.Join(dir, "panel.exe"), nil }, os.Stat).State.String()
	}
	if got := probe(); got != "unknown" {
		t.Fatal(got)
	}
	for _, name := range []string{"openabstractions.exe", "openabstractionsw.exe"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("inert payload witness"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := probe(); got != "installed" {
		t.Fatal(got)
	}
}
