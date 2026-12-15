package bootstrap

import (
	"context"
	"errors"
	"golang.org/x/sys/windows"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

type registeredFixture struct {
	state, location string
	scope           uint32
	version         string
}

func fixtureQueries(t *testing.T, records []registeredFixture) installationQueries {
	t.Helper()
	return installationQueries{
		related: func(upgrade string, index uint32) (string, error) {
			if upgrade != runtimeUpgradeCode {
				t.Fatal("wrong product family")
			}
			if index >= uint32(len(records)) {
				return "", windows.ERROR_NO_MORE_ITEMS
			}
			return string(rune('A' + index)), nil
		},
		property: func(product string, scope uint32, key string) (string, error) {
			record := records[int(product[0]-'A')]
			if scope != record.scope {
				return "", windows.ERROR_UNKNOWN_PRODUCT
			}
			if key == "State" {
				return record.state, nil
			}
			if key == "InstallLocation" {
				return record.location, nil
			}
			if key == "VersionString" {
				return record.version, nil
			}
			t.Fatalf("unexpected property %q", key)
			return "", nil
		},
	}
}

func TestTrustedInstallationSelection(t *testing.T) {
	ctx := context.Background()
	for _, scope := range []uint32{1, 2, 4} {
		dir := t.TempDir()
		selected, err := selectWindowsInstallation(ctx, "S-1-5-21-1-2-3-1001", `\\.\pipe\test`, false, fixtureQueries(t, []registeredFixture{{"5", dir, scope, ""}}))
		if err != nil {
			t.Fatal(err)
		}
		if selected.Server.Program != filepath.Join(dir, "tools", "openabstractions.exe") || selected.Server.Principal.SID != "S-1-5-21-1-2-3-1001" {
			t.Fatalf("incorrect runtime account/image: %+v", selected)
		}
		if selected.EndpointFromEnvironment {
			t.Fatalf("endpoint not named by the environment: %+v", selected)
		}
		environment, err := selectWindowsInstallation(ctx, "S-1-5-21-1-2-3-1001", `\\.\pipe\test`, true, fixtureQueries(t, []registeredFixture{{"5", dir, scope, ""}}))
		if err != nil {
			t.Fatal(err)
		}
		if !environment.EndpointFromEnvironment {
			t.Fatalf("endpoint named by the environment: %+v", environment)
		}
	}
	for _, tc := range []struct {
		name    string
		records []registeredFixture
		want    error
	}{
		{"missing", nil, ErrNoTrustedInstallation},
		{"advertised", []registeredFixture{{"1", t.TempDir(), 2, ""}}, ErrNoTrustedInstallation},
		{"relative", []registeredFixture{{"5", "relative", 2, ""}}, ErrNoTrustedInstallation},
		{"remote", []registeredFixture{{"5", `\\server\share`, 2, ""}}, ErrNoTrustedInstallation},
		{"state", []registeredFixture{{"7", t.TempDir(), 2, ""}}, ErrNoTrustedInstallation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := selectWindowsInstallation(ctx, "S-1-5-21-1-2-3-1001", `\\.\pipe\test`, false, fixtureQueries(t, tc.records))
			if !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
			// Only a completed enumeration that found nothing installed is
			// ErrNotInstalled; a refused record is another cause.
			if absent := tc.name == "missing" || tc.name == "advertised"; errors.Is(err, ErrNotInstalled) != absent {
				t.Fatalf("not installed = %v, want %v: %v", errors.Is(err, ErrNotInstalled), absent, err)
			}
		})
	}
}

func TestTrustedInstallationErrorsAndBudget(t *testing.T) {
	q := fixtureQueries(t, []registeredFixture{{"5", t.TempDir(), 2, ""}})
	q.related = func(string, uint32) (string, error) { return "", windows.ERROR_ACCESS_DENIED }
	if _, err := selectWindowsInstallation(context.Background(), "S-1-5-21-1-2-3-1001", "endpoint", false, q); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	q = fixtureQueries(t, []registeredFixture{{"5", t.TempDir(), 2, ""}})
	original := q.related
	q.related = func(s string, i uint32) (string, error) { cancel(); return original(s, i) }
	q.property = func(string, uint32, string) (string, error) {
		t.Fatal("query continued after cancellation")
		return "", nil
	}
	if _, err := selectWindowsInstallation(ctx, "S-1-5-21-1-2-3-1001", "endpoint", false, q); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestMSIQueryABIReadOnlyMissingProduct(t *testing.T) {
	// Query an unrelated fixed GUID only. No product is installed or changed.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for _, proc := range []*windows.LazyProc{enumRelatedProc, productInfoProc} {
		if err := proc.Find(); err != nil {
			t.Fatal(err)
		}
	}
	const absent = "{CD5DD73A-65E0-4E81-A5A2-A6D98D4A8F0B}"
	if _, err := relatedProduct(absent, 0); !errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
		t.Fatalf("native related query: %v", err)
	}
	if _, err := installedProperty(absent, 4, "State"); !errors.Is(err, windows.ERROR_UNKNOWN_PRODUCT) {
		t.Fatalf("native product query: %v", err)
	}
}

// Two registered installations: the per-machine one wins (install scope
// ruling 2026-11-22, design C), unless its runtime program is gone; of two
// in one scope the newest wins. Neither is refused.
func TestTwoInstallationsSelectOne(t *testing.T) {
	ctx := context.Background()
	const sid = "S-1-5-21-1-2-3-1001"
	machine, user := t.TempDir(), t.TempDir()
	program := func(dir string) string { return filepath.Join(dir, "tools", "openabstractions.exe") }
	choose := func(records []registeredFixture, present func(string) bool) string {
		t.Helper()
		q := fixtureQueries(t, records)
		q.present = present
		selected, err := selectWindowsInstallation(ctx, sid, `\.\pipe\test`, false, q)
		if err != nil {
			t.Fatal(err)
		}
		return selected.Server.Program
	}
	for _, records := range [][]registeredFixture{
		{{"5", machine, 4, "0.8.0"}, {"5", user, 2, "0.8.0"}},
		{{"5", user, 2, "0.8.1"}, {"5", machine, 4, "0.8.0"}},
		{{"5", user, 1, "0.8.0"}, {"5", machine, 4, "0.8.0"}},
	} {
		if got := choose(records, nil); got != program(machine) {
			t.Fatalf("per-machine install not chosen from %v: %s", records, got)
		}
	}
	onlyUser := func(p string) bool { return p == program(user) }
	if got := choose([]registeredFixture{{"5", machine, 4, "0.8.0"}, {"5", user, 2, "0.8.0"}}, onlyUser); got != program(user) {
		t.Fatalf("install without a runtime program chosen: %s", got)
	}
	other := t.TempDir()
	if got := choose([]registeredFixture{{"5", user, 2, "0.8.0"}, {"5", other, 1, "0.8.1"}}, nil); got != program(other) {
		t.Fatalf("newest of two per-user installs not chosen: %s", got)
	}
}

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"0.8.1", "0.8.0", 1}, {"0.8.0", "0.8.0", 0}, {"0.10.0", "0.9.9", 1}, {"", "0.0.1", -1}, {"1.0", "1.0.0", 0}} {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Fatalf("%s vs %s: %d", c.a, c.b, got)
		}
	}
}

// More registered products than the bound are refused: a user can register
// per-user products under OA's upgrade code, and Windows may list them before
// the per-machine install.
func TestOverBoundEnumerationIsRefused(t *testing.T) {
	records := make([]registeredFixture, 0, maxRelatedProducts+1)
	for i := 0; i < maxRelatedProducts; i++ {
		records = append(records, registeredFixture{"5", t.TempDir(), 2, "9.9.9"})
	}
	records = append(records, registeredFixture{"5", t.TempDir(), 4, "0.8.1"})
	q := installationQueries{
		related: func(upgrade string, index uint32) (string, error) {
			if index >= uint32(len(records)) {
				return "", windows.ERROR_NO_MORE_ITEMS
			}
			return strconv.Itoa(int(index)), nil
		},
		property: func(product string, scope uint32, key string) (string, error) {
			i, _ := strconv.Atoi(product)
			record := records[i]
			if scope != record.scope {
				return "", windows.ERROR_UNKNOWN_PRODUCT
			}
			switch key {
			case "State":
				return record.state, nil
			case "InstallLocation":
				return record.location, nil
			}
			return record.version, nil
		},
	}
	if _, err := selectWindowsInstallation(context.Background(), "S-1-5-21-1-2-3-1001", `\\.\pipe\test`, false, q); !errors.Is(err, ErrAmbiguousInstallation) {
		t.Fatalf("over-bound enumeration selected: %v", err)
	}
}
