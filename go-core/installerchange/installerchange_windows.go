package installerchange

import (
	"context"
	"os/exec"
	"path/filepath"
	"unsafe"

	"github.com/openabstractions/abstraction-facade/go-core/childproc"
	"golang.org/x/sys/windows"
)

var installProduct = windows.NewLazySystemDLL("msi.dll").NewProc("MsiInstallProductW")

// Msiexec runs the system folder's msiexec.exe hidden with change.Arguments
// and waits for it.
func Msiexec(ctx context.Context, change Change) error {
	if real, err := Admit(change); !real {
		return err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	return childproc.Hidden(exec.CommandContext(ctx, filepath.Join(system, "msiexec.exe"), change.Arguments...)).Run()
}

// InstallProduct is MsiInstallProductW of change.Package with the command
// line properties, its Windows Installer code. Under test a stand-in's nil
// answer is code 0.
func InstallProduct(change Change, properties string) (uint32, error) {
	if real, err := Admit(change); !real {
		return 0, err
	}
	path, err := windows.UTF16PtrFromString(change.Package)
	if err != nil {
		return 0, err
	}
	command, err := windows.UTF16PtrFromString(properties)
	if err != nil {
		return 0, err
	}
	code, _, _ := installProduct.Call(uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(command)))
	return uint32(code), nil
}
