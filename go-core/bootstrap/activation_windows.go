package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	identity "github.com/openabstractions/abstraction-identity"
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

func systemActivationEnv() activationEnv {
	return activationEnv{
		elevated: func() (bool, error) { return windows.GetCurrentProcessToken().IsElevated(), nil },
		stat:     os.Stat,
		run:      runActivationCommand,
		now:      time.Now,
		verify: func(f *os.File) (identity.Code, identity.Proof, error) {
			return identity.VerifyHeldFile(f, nil)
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

// runtimeSignatureAdmits decides whether the held runtime image may start.
// A signed image starts only when it is OA's (ownpublisher.Signed): OA's
// release signature that Windows accepted, or a development key the
// machine's trust list holds for OA's development publisher. An image with
// no signature starts when unsigned admits it; an intact one under a root
// this machine does not trust stands only through identity's developer-machine
// rule, and untrusted names why that rule refused it. A tampered, foreign-signed
// or unreadable image starts nowhere.
func runtimeSignatureAdmits(code identity.Code, proof identity.Proof, err error, unsigned, untrusted func() error) error {
	switch {
	case err != nil:
		return fmt.Errorf("its signature could not be read: %w", err)
	case proof == identity.ProofUnsigned:
		return unsigned()
	case proof == identity.ProofInvalid && code.Status == identity.StatusUntrustedRoot:
		if reason := untrusted(); reason != nil {
			return fmt.Errorf("its signature has an untrusted root, and %w", reason)
		}
		return errors.New("its signature has an untrusted root, and its certificate is not a valid code-signing certificate")
	case ownpublisher.Signed(identity.ImageEvidence{Code: code, Proof: proof}):
		return nil
	case code.DevPublisher != "":
		return fmt.Errorf("its development key does not stand for %s", ownpublisher.DevPublisher)
	case proof != identity.ProofBound || !code.Trusted || code.Catalog:
		return fmt.Errorf("its signature is not trusted: %s", code.Status)
	}
	return fmt.Errorf("it is signed by %q, not by OpenAbstractions", code.Subject)
}

// unsignedAdmits starts an unsigned runtime only where no user can have
// changed it: the file and every folder above it are owned and writable only
// by SYSTEM, Administrators and TrustedInstaller, as in a machine install.
func unsignedAdmits(program string, env activationEnv) error {
	owned := env.machineOwned(program)
	if owned == nil {
		return nil
	}
	return fmt.Errorf("it carries no signature and sits in a folder other users can change (%v); unsigned runtimes start only from an administrator-owned folder. Sign development builds with a key from openabstractions dev trust", owned)
}

// windowlessImageName is the host image `openabstractions.exe start`
// launches from its own folder.
const windowlessImageName = "openabstractionsw.exe"

// admitHeld verifies the held image's signature; an unsigned image is judged
// by the folder its final path names.
func admitHeld(held *os.File, final string, env activationEnv) error {
	code, proof, err := env.verify(held)
	return runtimeSignatureAdmits(code, proof, err, func() error { return unsignedAdmits(final, env) }, func() error { return identity.DeveloperMachine(windows.Handle(held.Fd())) })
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

// handleFinalPath is the drive-letter path the kernel reports for h
// (VOLUME_NAME_DOS, flag 0).
func handleFinalPath(h windows.Handle) (string, error) {
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			path := windows.UTF16ToString(buf[:n])
			if strings.HasPrefix(path, `\\?\UNC\`) {
				return "", fmt.Errorf("%s is on a network share", path)
			}
			return strings.TrimPrefix(path, `\\?\`), nil
		}
		buf = make([]uint16, n)
	}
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
