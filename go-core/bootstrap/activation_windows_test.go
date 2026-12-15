package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"github.com/openabstractions/abstraction-facade/go-core/ownpublisher"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
	"golang.org/x/sys/windows"
)

// TestActivationHelperProcess is a stand-in `openabstractions.exe start`: a
// copy of this test binary under that name. It records its arguments and exits
// with the requested status.
func TestActivationHelperProcess(t *testing.T) {
	record := os.Getenv("OA_ACTIVATION_HELPER")
	if record == "" {
		return
	}
	os.WriteFile(record, []byte(strings.Join(os.Args[1:], "\n")), 0o600)
	code, _ := strconv.Atoi(os.Getenv("OA_ACTIVATION_EXIT"))
	fmt.Println("activation helper output", os.Getenv("OA_ACTIVATION_OUTPUT"))
	os.Exit(code)
}

var fixedNow = time.Now()

type fakeActivation struct {
	elevated bool
	code     int
	output   string // start's output; empty prints the upgrade record
	runs     [][]string
}

func (f *fakeActivation) env(stat func(string) (os.FileInfo, error)) activationEnv {
	return activationEnv{
		elevated: func() (bool, error) { return f.elevated, nil },
		stat:     stat,
		run: func(_ context.Context, program string, args ...string) (string, int, error) {
			f.runs = append(f.runs, append([]string{program}, args...))
			if f.output != "" {
				return f.output, f.code, nil
			}
			return "openabstractions: an upgrade of this installation is in progress: C:\\OA is being replaced\n", f.code, nil
		},
		now: func() time.Time { return fixedNow },
		verify: func(*os.File) (identity.Code, identity.Proof, error) {
			return ownpublisher.WindowsRelease(), identity.ProofBound, nil
		},
		machineOwned: func(string) error { return errors.New("user-writable") },
	}
}

func installedSelection(t *testing.T) (Selection, string) {
	dir := filepath.Join(t.TempDir(), "tools")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "openabstractions.exe")
	for _, image := range []string{program, filepath.Join(dir, windowlessImageName)} {
		if err := os.WriteFile(image, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Selection{Endpoint: `\\.\pipe\oa-activation-test`, Server: listen.ServerExpectation{Program: program}}, finalPath(t, program)
}

// finalPath is the path activation starts for program: its held final path.
func finalPath(t *testing.T, program string) string {
	f, final, err := holdProgram(program)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	return final
}

func TestActivationRunsTheInstalledStartWithinTheCallersBudget(t *testing.T) {
	selection, program := installedSelection(t)
	fake := &fakeActivation{}
	ctx, cancel := context.WithDeadline(context.Background(), fixedNow.Add(7500*time.Millisecond))
	defer cancel()
	if err := activateWith(ctx, selection, fake.env(os.Stat)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fake.runs, [][]string{{program, "start", "--timeout", "7.5s"}}) {
		t.Fatalf("runs %v", fake.runs)
	}
	fake = &fakeActivation{}
	if err := activateWith(context.Background(), selection, fake.env(os.Stat)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fake.runs, [][]string{{program, "start", "--timeout", "20s"}}) {
		t.Fatalf("runs without a deadline %v", fake.runs)
	}
}

// start's codes come from the binary's one table (RUN-E2): 1 is not now and
// names the upgrade exclusion in its record, 3 is refused, 5 is failed.
func TestActivationReportsAnUpgradeInProgress(t *testing.T) {
	selection, _ := installedSelection(t)
	fake := &fakeActivation{code: 1}
	err := activateWith(context.Background(), selection, fake.env(os.Stat))
	if !errors.Is(err, ErrUpgradeInProgress) || !strings.Contains(err.Error(), "upgrade of this installation is in progress") {
		t.Fatalf("exit 1 naming the exclusion: %v", err)
	}
	fake = &fakeActivation{code: 1, output: "openabstractions: the runtime could not be reached\n"}
	if err := activateWith(context.Background(), selection, fake.env(os.Stat)); err == nil || errors.Is(err, ErrUpgradeInProgress) || errors.Is(err, ErrActivationRefused) {
		t.Fatalf("exit 1 without the exclusion: %v", err)
	}
	fake = &fakeActivation{code: 3, output: "start: virtualized_caller_no_shell\n"}
	if err := activateWith(context.Background(), selection, fake.env(os.Stat)); !errors.Is(err, ErrActivationRefused) {
		t.Fatalf("exit 3: %v", err)
	}
	fake = &fakeActivation{code: 5}
	if err := activateWith(context.Background(), selection, fake.env(os.Stat)); err == nil || errors.Is(err, ErrUpgradeInProgress) || errors.Is(err, ErrActivationRefused) {
		t.Fatalf("exit 5: %v", err)
	}
}

func TestActivationRefusesWithoutLaunching(t *testing.T) {
	selection, program := installedSelection(t)
	elevated := &fakeActivation{elevated: true}
	if err := activateWith(context.Background(), selection, elevated.env(os.Stat)); !errors.Is(err, ErrActivationRefused) || len(elevated.runs) != 0 {
		t.Fatalf("elevated caller: %v runs=%v", err, elevated.runs)
	}
	for name, change := range map[string]func(*Selection){
		"relative program":     func(s *Selection) { s.Server.Program = `tools\openabstractions.exe` },
		"another program":      func(s *Selection) { s.Server.Program = filepath.Join(filepath.Dir(program), "openabstractionsw.exe") },
		"no program":           func(s *Selection) { s.Server.Program = "" },
		"missing installation": func(s *Selection) { s.Server.Program = filepath.Join(t.TempDir(), "openabstractions.exe") },
	} {
		fake := &fakeActivation{}
		changed := selection
		change(&changed)
		if err := activateWith(context.Background(), changed, fake.env(os.Stat)); err == nil || len(fake.runs) != 0 {
			t.Fatalf("%s: %v runs=%v", name, err, fake.runs)
		}
	}
}

// The real runner against a copy of this binary named openabstractions.exe:
// its exit status 1 naming the upgrade exclusion and its 3 are the typed
// refusals, and the arguments reach it.
func TestActivationOfARealProgramCopy(t *testing.T) {
	if windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("elevated: activation refuses this token before launching")
	}
	dir := filepath.Join(t.TempDir(), "tools")
	os.MkdirAll(dir, 0o700)
	program := filepath.Join(dir, "openabstractions.exe")
	source, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	target, err := os.Create(program)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(target, source)
	source.Close()
	target.Close()
	if copyErr != nil {
		t.Fatal(copyErr)
	}
	if data, err := os.ReadFile(program); err != nil || os.WriteFile(filepath.Join(dir, windowlessImageName), data, 0o700) != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "args")
	t.Setenv("OA_ACTIVATION_HELPER", record)
	selection := Selection{Server: listen.ServerExpectation{Program: program}}
	env := systemActivationEnv()
	env.machineOwned = func(string) error { return nil } // this unsigned copy stands in for a machine install
	run := env.run
	env.run = func(ctx context.Context, program string, args ...string) (string, int, error) {
		return run(ctx, program, append([]string{"-test.run=^TestActivationHelperProcess$", "--"}, args...)...)
	}
	t.Setenv("OA_ACTIVATION_OUTPUT", startUpgradeRecord)
	for code, want := range map[string]error{"0": nil, "1": ErrUpgradeInProgress, "3": ErrActivationRefused} {
		t.Setenv("OA_ACTIVATION_EXIT", code)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := activateWith(ctx, selection, env)
		cancel()
		if (want == nil && err != nil) || (want != nil && !errors.Is(err, want)) {
			t.Fatalf("exit %s: %v", code, err)
		}
		args, _ := os.ReadFile(record)
		if !strings.Contains(string(args), "start\n--timeout\n") {
			t.Fatalf("exit %s: arguments %q", code, args)
		}
	}
	if err := ActivateInstalled(context.Background(), Selection{Server: listen.ServerExpectation{Program: filepath.Join(t.TempDir(), "openabstractions.exe")}}); !errors.Is(err, ErrNoTrustedInstallation) {
		t.Fatalf("no installed program: %v", err)
	}
}

// copyProgram copies source into a fresh per-user-style folder as
// openabstractions.exe, then applies change to its bytes.
func copyProgram(t *testing.T, source string, change func([]byte)) string {
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	change(data)
	dir := filepath.Join(t.TempDir(), "Programs", "OpenAbstractions")
	os.MkdirAll(dir, 0o700)
	program := filepath.Join(dir, "openabstractions.exe")
	for _, image := range []string{program, filepath.Join(dir, windowlessImageName)} {
		if err := os.WriteFile(image, data, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return program
}

// A runtime in a user-writable folder starts only with OA's trusted
// signature: unsigned, tampered and foreign-signed images are refused through
// the real signature check, and nothing runs.
func TestActivationRefusesAnImageWithoutOASignature(t *testing.T) {
	if windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("elevated: activation refuses this token before the signature check")
	}
	signed := filepath.Join(os.Getenv("SystemRoot"), "System32", "notepad.exe")
	if _, err := os.Stat(signed); err != nil {
		signed = filepath.Join(os.Getenv("SystemRoot"), "System32", "where.exe")
	}
	cases := map[string]struct {
		program string
		want    string
	}{
		"unsigned": {copyProgram(t, os.Args[0], func([]byte) {}), "carries no signature"},
		"tampered": {copyProgram(t, signed, func(b []byte) { b[len(b)/2] ^= 0xff }), "signature"},
		"foreign":  {copyProgram(t, signed, func([]byte) {}), "signature"},
	}
	for name, c := range cases {
		env := systemActivationEnv()
		ran := false
		env.run = func(context.Context, string, ...string) (string, int, error) { ran = true; return "", 0, nil }
		err := activateWith(context.Background(), Selection{Server: listen.ServerExpectation{Program: c.program}}, env)
		if !errors.Is(err, ErrActivationRefused) || !strings.Contains(err.Error(), c.want) || ran {
			t.Fatalf("%s: %v ran=%v", name, err, ran)
		}
	}
	fake := &fakeActivation{}
	selection, _ := installedSelection(t)
	if err := activateWith(context.Background(), selection, fake.env(os.Stat)); err != nil || len(fake.runs) != 1 {
		t.Fatalf("OA-signed image: %v runs=%v", err, fake.runs)
	}
}

// An unsigned image in a user-writable folder is refused by the real owner
// and access check; the same image starts where only administrators own and
// change it.
func TestUnsignedActivationNeedsAnAdministratorOwnedFolder(t *testing.T) {
	if windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("elevated: activation refuses this token before the signature check")
	}
	program := copyProgram(t, os.Args[0], func([]byte) {})
	env := systemActivationEnv()
	ran := 0
	env.run = func(context.Context, string, ...string) (string, int, error) { ran++; return "", 0, nil }
	selection := Selection{Server: listen.ServerExpectation{Program: program}}
	err := activateWith(context.Background(), selection, env)
	if !errors.Is(err, ErrActivationRefused) || !strings.Contains(err.Error(), "administrator-owned") || ran != 0 {
		t.Fatalf("user-writable folder: %v ran=%d", err, ran)
	}
	env.machineOwned = func(string) error { return nil }
	if err := activateWith(context.Background(), selection, env); err != nil || ran != 1 {
		t.Fatalf("administrator-owned folder: %v ran=%d", err, ran)
	}
}

// start launches openabstractionsw.exe beside the program as the host, so an
// OA-signed openabstractions.exe with an unsigned or missing twin in a
// user-writable folder starts nothing.
func TestActivationAdmitsTheWindowlessHostImageToo(t *testing.T) {
	selection, program := installedSelection(t)
	fake := &fakeActivation{}
	env := fake.env(os.Stat)
	signed := env.verify
	env.verify = func(f *os.File) (identity.Code, identity.Proof, error) {
		if strings.EqualFold(filepath.Base(f.Name()), windowlessImageName) {
			return identity.Code{}, identity.ProofUnsigned, nil
		}
		return signed(f)
	}
	err := activateWith(context.Background(), selection, env)
	if !errors.Is(err, ErrActivationRefused) || !strings.Contains(err.Error(), windowlessImageName) || len(fake.runs) != 0 {
		t.Fatalf("unsigned host image: %v runs=%v", err, fake.runs)
	}
	if err := os.Remove(filepath.Join(filepath.Dir(program), windowlessImageName)); err != nil {
		t.Fatal(err)
	}
	if err := activateWith(context.Background(), selection, fake.env(os.Stat)); !errors.Is(err, ErrNoTrustedInstallation) || len(fake.runs) != 0 {
		t.Fatalf("missing host image: %v runs=%v", err, fake.runs)
	}
}

// A selection reached through a junction starts the held file by its final
// path, so retargeting the junction after the check changes nothing started.
func TestActivationStartsTheHeldFinalPath(t *testing.T) {
	_, program := installedSelection(t)
	link := filepath.Join(t.TempDir(), "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Dir(program)).CombinedOutput(); err != nil {
		t.Skipf("no junction: %v %s", err, out)
	}
	t.Cleanup(func() { os.Remove(link) })
	fake := &fakeActivation{output: "started\n"}
	selection := Selection{Server: listen.ServerExpectation{Program: filepath.Join(link, "openabstractions.exe")}}
	if err := activateWith(context.Background(), selection, fake.env(os.Stat)); err != nil {
		t.Fatal(err)
	}
	if len(fake.runs) != 1 || fake.runs[0][0] != program {
		t.Fatalf("runs %v, want %s", fake.runs, program)
	}
}

// A development-signed image stands only through identity's developer-machine
// rule. Its verdict starts the runtime; an untrusted root the rule refused
// names the untrusted root, and a bad digest starts nothing.
func TestUntrustedRootActivationFollowsTheDeveloperMachineRule(t *testing.T) {
	if windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("elevated: activation refuses this token before the signature check")
	}
	program := copyProgram(t, os.Args[0], func([]byte) {})
	selection := Selection{Server: listen.ServerExpectation{Program: program}}
	cases := []struct {
		name  string
		code  identity.Code
		proof identity.Proof
		want  string
	}{
		{"developer machine", identity.Code{Status: identity.StatusDeveloperMachine, DevMachine: true}, identity.ProofUnsigned, ""},
		{"untrusted root refused", identity.Code{Status: identity.StatusUntrustedRoot}, identity.ProofInvalid, "untrusted root"},
		{"bad digest", identity.Code{Status: "signed, but the file has been modified since it was signed"}, identity.ProofInvalid, "not trusted"},
	}
	for _, c := range cases {
		env := systemActivationEnv()
		env.machineOwned = func(string) error { return nil }
		env.verify = func(*os.File) (identity.Code, identity.Proof, error) { return c.code, c.proof, nil }
		ran := 0
		env.run = func(context.Context, string, ...string) (string, int, error) { ran++; return "", 0, nil }
		err := activateWith(context.Background(), selection, env)
		if c.want == "" {
			if err != nil || ran != 1 {
				t.Fatalf("%s: %v ran=%d", c.name, err, ran)
			}
			continue
		}
		if !errors.Is(err, ErrActivationRefused) || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "carries no signature") || ran != 0 {
			t.Fatalf("%s: %v ran=%d", c.name, err, ran)
		}
	}
}
