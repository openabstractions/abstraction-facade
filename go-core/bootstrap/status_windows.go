package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"unsafe"

	wire "github.com/openabstractions/abstraction-facade/go-core/go/abstraction/facade"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// SupervisorName uses User Manager's context for the actual process session and
// token user. Its LUID is independent of AuthenticationId and the logon SID.
// An existing service must be a per-user instance before it can be selected.
func SupervisorName() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	var session uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); err != nil {
		return "", err
	}
	return supervisorNameForContext(session, user.User.Sid, readUserManagerContext, supervisorInstanceType)
}

func readUserManagerContext(path string) (uint64, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return 0, err
	}
	defer key.Close()
	value, kind, err := key.GetIntegerValue("contextLuid")
	if err != nil {
		return 0, err
	}
	if kind != registry.DWORD && kind != registry.QWORD {
		return 0, errors.New("User Manager contextLuid is not an integer")
	}
	return value, nil
}

func supervisorInstanceType(name string) (uint32, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(manager)
	encoded, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	service, err := windows.OpenService(manager, encoded, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(service)
	var status windows.SERVICE_STATUS_PROCESS
	var size uint32
	if err := windows.QueryServiceStatusEx(service, windows.SC_STATUS_PROCESS_INFO, (*byte)(unsafe.Pointer(&status)), uint32(unsafe.Sizeof(status)), &size); err != nil {
		return 0, err
	}
	return status.ServiceType, nil
}

func supervisorNameForContext(session uint32, sid *windows.SID, read func(string) (uint64, error), query func(string) (uint32, error)) (string, error) {
	if sid == nil || !sid.IsValid() {
		return "", errors.New("current token user unavailable")
	}
	path := fmt.Sprintf(`SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon\VolatileUserMgrKey\%d\%s`, session, sid.String())
	value, err := read(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", os.ErrNotExist // Exact sentinel only for absent context; unrelated query errors remain refusals.
		}
		return "", fmt.Errorf("current User Manager context: %w", err)
	}
	if value == 0 {
		return "", errors.New("current User Manager contextLuid is zero")
	}
	name := fmt.Sprintf("OpenAbstractionsSupervisor_%x", value)
	kind, err := query(name)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return name, nil // Existing missing-service activation and payload observation own this case.
	}
	if err != nil {
		return "", fmt.Errorf("current supervisor instance query: %w", err)
	}
	if kind&0x80 == 0 { // SERVICE_USERSERVICE_INSTANCE
		return "", errors.New("current supervisor is not a per-user service instance")
	}
	return name, nil
}

func observeInstalled(ctx context.Context) wire.BootstrapObservation {
	name, err := SupervisorName()
	if err != nil {
		if err == os.ErrNotExist {
			return observeWindowsPayload(os.Executable, os.Stat)
		}
		return statusEvidence(wire.BootstrapStateUnknown, "process session identity unavailable")
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return statusEvidence(wire.BootstrapStateUnknown, "system command directory unavailable")
	}
	return observeWindows(ctx, name, filepath.Join(system, "sc.exe"), statusCommand, os.Executable, os.Stat)
}

var serviceState = regexp.MustCompile(`(?m)^\s*STATE\s*:\s*([1-7])\s`)

func observeWindows(ctx context.Context, name, sc string, run func(context.Context, string, ...string) (string, error), executable func() (string, error), stat func(string) (os.FileInfo, error)) wire.BootstrapObservation {
	out, err := run(ctx, sc, "query", name)
	if err == nil {
		matches := serviceState.FindAllStringSubmatch(out, -1)
		if len(matches) != 1 {
			return statusEvidence(wire.BootstrapStateUnknown, "unrecognized service state response")
		}
		m := matches[0]
		switch m[1] {
		case "2":
			return statusEvidence(wire.BootstrapStateStarting, "current-session supervisor is start-pending")
		case "4":
			return statusEvidence(wire.BootstrapStateRunning, "current-session supervisor is running; capability readiness is separate")
		default:
			return statusEvidence(wire.BootstrapStateInstalled, "current-session supervisor is registered but not running")
		}
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1060 {
		return statusEvidence(wire.BootstrapStateUnknown, "supervisor query failed: "+err.Error())
	}
	return observeWindowsPayload(executable, stat)
}

func observeWindowsPayload(executable func() (string, error), stat func(string) (os.FileInfo, error)) wire.BootstrapObservation {
	self, err := executable()
	if err != nil {
		return statusEvidence(wire.BootstrapStateUnknown, "current executable path unavailable")
	}
	// A sibling is payload evidence only. Missing siblings say nothing about
	// installations elsewhere or a compatible runtime owned by another host.
	for _, file := range []string{"openabstractions.exe", "openabstractionsw.exe"} {
		path := filepath.Join(filepath.Dir(self), file)
		info, err := stat(path)
		if err != nil || !filepath.IsAbs(path) || !info.Mode().IsRegular() {
			return statusEvidence(wire.BootstrapStateUnknown, "no verified installation in the current executable directory")
		}
	}
	return statusEvidence(wire.BootstrapStateInstalled, "runtime and windowless host sibling payloads are present; active supervision is unverified")
}
