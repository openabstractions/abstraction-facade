package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/fileid"
	"github.com/openabstractions/abstraction-identity/go/trustedpath"

	"github.com/openabstractions/abstraction-facade/go-core/childproc"
	"github.com/openabstractions/abstraction-facade/go-core/ownpublisher"
)

type activationEnv struct {
	elevated func() (bool, error)
	stat     func(string) (os.FileInfo, error)
	// run executes program with args and returns its combined bounded output and
	// exit status; err reports a failure to run or wait, not a nonzero exit.
	run func(ctx context.Context, program string, args ...string) (string, int, error)
	now func() time.Time
	// verify reads the Authenticode signature of the held program file.
	verify func(*os.File) (identity.Code, identity.Proof, error)
	// machineOwned reports nil when only SYSTEM, Administrators and
	// TrustedInstaller own and can change the program and its folders.
	machineOwned func(string) error
}

// runtimeImageVerify and runtimeImageInfo are the runtime image's
// cached-revocation check and its log line; tests replace them.
var (
	runtimeImageVerify = identity.VerifyHeldFileCachedRevocation
	runtimeImageInfo   = slog.Info
)

func systemActivationEnv() activationEnv {
	return activationEnv{
		elevated: func() (bool, error) { return windows.GetCurrentProcessToken().IsElevated(), nil },
		stat:     os.Stat,
		run:      runActivationCommand,
		now:      time.Now,
		verify: func(f *os.File) (identity.Code, identity.Proof, error) {
			return runtimeImageVerdict(f, runtimeImageVerify, runtimeImageInfo)
		},
		machineOwned: func(program string) error {
			return trustedpath.CheckExecutable(program, trustedpath.MachineOwners())
		},
	}
}

func activateInstalled(ctx context.Context, selection Selection) error {
	return activations.do(ctx, selection.Server.Program, func(ctx context.Context) error {
		return activateWith(ctx, selection, systemActivationEnv())
	})
}

// activations runs one start per program at a time in this process. A
// caller that arrives while a start runs waits for that start's outcome. A
// start that ended on its own caller's deadline or cancellation leaves the
// waiters with live contexts to start again.
var activations activationFlights

type activationFlights struct {
	mu      sync.Mutex
	flights map[string]*activationFlight
}

type activationFlight struct {
	done    chan struct{}
	err     error
	waiters int // callers sharing this start; guarded by activationFlights.mu
}

func (f *activationFlights) do(ctx context.Context, program string, start func(context.Context) error) error {
	key := identity.PathNameKey(filepath.Clean(program))
	f.mu.Lock()
	if f.flights == nil {
		f.flights = map[string]*activationFlight{}
	}
	for {
		running, ok := f.flights[key]
		if !ok {
			break
		}
		running.waiters++
		f.mu.Unlock()
		select {
		case <-running.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		if !errors.Is(running.err, context.Canceled) && !errors.Is(running.err, context.DeadlineExceeded) || ctx.Err() != nil {
			return running.err
		}
		f.mu.Lock()
	}
	running := &activationFlight{done: make(chan struct{})}
	f.flights[key] = running
	f.mu.Unlock()
	running.err = start(ctx)
	f.mu.Lock()
	delete(f.flights, key)
	f.mu.Unlock()
	close(running.done)
	return running.err
}

func activateWith(ctx context.Context, selection Selection, env activationEnv) error {
	program := selection.Server.Program
	if !filepath.IsAbs(program) || !identity.SamePathName(filepath.Base(program), "openabstractions.exe") {
		return fmt.Errorf("%w: the selected installation names no openabstractions.exe", ErrActivationRefused)
	}
	info, err := env.stat(program)
	if err != nil {
		return fmt.Errorf("%w: installed %s: %v", ErrNoTrustedInstallation, program, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: installed %s is not a regular file", ErrNoTrustedInstallation, program)
	}
	elevated, err := env.elevated()
	if err != nil {
		return fmt.Errorf("%w: the caller's token elevation is unknown: %v", ErrActivationRefused, err)
	}
	if elevated {
		return fmt.Errorf("%w: the caller's token is elevated, and the installed runtime starts only in the user's unelevated session", ErrActivationRefused)
	}
	held, final, err := holdProgram(program)
	if err != nil {
		return fmt.Errorf("%w: installed %s: %v", ErrNoTrustedInstallation, program, err)
	}
	defer held.Close()
	if err := admitHeld(held, final, env); err != nil {
		return fmt.Errorf("%w: installed %s: %v", ErrActivationRefused, program, err)
	}
	// start launches the windowless image beside it as the host, so that
	// image is held and admitted too. It must sit in the held program's own
	// folder under its own name: a link there could change after the check.
	twin := filepath.Join(filepath.Dir(final), windowlessImageName)
	heldTwin, twinFinal, err := holdProgram(twin)
	if err != nil {
		return fmt.Errorf("%w: installed %s: %v", ErrNoTrustedInstallation, twin, err)
	}
	defer heldTwin.Close()
	if !identity.SamePathName(twinFinal, twin) {
		return fmt.Errorf("%w: installed %s leads to %s", ErrActivationRefused, twin, twinFinal)
	}
	if err := admitHeld(heldTwin, twinFinal, env); err != nil {
		return fmt.Errorf("%w: installed %s: %v", ErrActivationRefused, twin, err)
	}
	// The held file's final path names no junction or link, and its folders
	// cannot be renamed while it is held, so this path starts the held bytes.
	output, status, err := env.run(ctx, final, "start", "--timeout", activationTimeout(ctx, env.now()).String())
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		return fmt.Errorf("bootstrap: run %s start: %w", program, err)
	}
	return startOutcome(status, strings.Join(strings.Fields(output), " "), program)
}

// unsignedAdmits starts an unsigned runtime only where no user can have
// changed it: the file and every folder above it are owned and writable only
// by SYSTEM, Administrators and TrustedInstaller, as in a machine install.
func unsignedAdmits(program string, env activationEnv) error {
	owned := env.machineOwned(program)
	if owned == nil {
		return nil
	}
	return fmt.Errorf("it sits in a folder other users can change (%v); unsigned runtimes start only from an administrator-owned folder. Sign development builds with a key from openabstractions dev trust", owned)
}

// windowlessImageName is the host image `openabstractions.exe start`
// launches from its own folder.
const windowlessImageName = "openabstractionsw.exe"

// admitHeld verifies the held image's signature; an unsigned image is judged
// by the folder its final path names.
func admitHeld(held *os.File, final string, env activationEnv) error {
	code, proof, err := env.verify(held)
	return identity.RuntimeImageAdmits(code, proof, err, identity.RuntimeImageRule{
		Own:       ownpublisher.Signed,
		Unsigned:  func() error { return unsignedAdmits(final, env) },
		Untrusted: func() error { return identity.DeveloperMachine(windows.Handle(held.Fd())) },
	})
}

// holdProgram opens path for reading and lets others only read it, so the
// verified bytes are the bytes CreateProcess maps. final is the handle's
// path after junctions, links and short names.
func holdProgram(path string) (*os.File, string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, "", err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, "", &os.PathError{Op: "open", Path: path, Err: err}
	}
	final, err := handleFinalPath(h)
	if err != nil {
		windows.CloseHandle(h)
		return nil, "", &os.PathError{Op: "name", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), final, nil
}

// handleFinalPath is the path the kernel reports for h (fileid.FinalPath):
// after junctions, links and 8.3 aliases, with \\?\ kept only while a name
// ends in a dot or a space, the one spelling that starts that file. A file
// on a network share is refused.
func handleFinalPath(h windows.Handle) (string, error) {
	path, err := fileid.FinalPath(h)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(path, `UNC\`) {
		return "", fmt.Errorf("%s is on a network share", path)
	}
	return path, nil
}

func runActivationCommand(ctx context.Context, program string, args ...string) (string, int, error) {
	cmd := childproc.Hidden(exec.CommandContext(ctx, program, args...))
	cmd.Dir = filepath.Dir(program)
	cmd.WaitDelay = 100 * time.Millisecond
	var output boundedStatusOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return output.String(), exit.ExitCode(), nil
	}
	if err != nil {
		return output.String(), -1, err
	}
	return output.String(), 0, nil
}

// runtimeImageVerdict verifies the held runtime image with revocation read
// from the machine's cache. A known revocation answers the revoked verdict,
// which refuses the start. With no cached answer the signature's own verdict
// decides and info writes one line.
func runtimeImageVerdict(f *os.File, verify func(*os.File) (identity.Code, identity.Proof, bool, error), info func(string, ...any)) (identity.Code, identity.Proof, error) {
	code, proof, revocationUnknown, err := verify(f)
	if err == nil && revocationUnknown {
		info("runtime revocation not cached; its signature decides", "program", f.Name())
	}
	return code, proof, err
}
