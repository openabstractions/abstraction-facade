package packaged

import (
	"context"
	"errors"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestPackagedActivationNativeArgumentsAndLifetime(t *testing.T) {
	for _, mode := range []string{"ok", "initialized", "init", "create", "empty", "activate", "pid", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			table := [4]uintptr{0, 0, 22, 33}
			object := unsafe.Pointer(&table[0])
			initialized, released, activated := 0, 0, 0
			api := packagedActivationCalls{
				initialize: func() error {
					if mode == "init" {
						return errors.New("init refused")
					}
					if mode == "initialized" {
						return syscall.Errno(1)
					}
					return nil
				},
				uninitialize: func() { initialized++ },
				create: func(clsid, iid *windows.GUID, result *unsafe.Pointer) uintptr {
					if clsid.Data1 != 0x45ba127d || iid.Data1 != 0x2e941141 {
						t.Fatal("wrong COM class")
					}
					if mode == "create" {
						return 0x80004005
					}
					if mode != "empty" {
						*result = unsafe.Pointer(&object)
					}
					if mode == "cancel" {
						cancel()
					}
					return 0
				},
				release: func(method uintptr, this unsafe.Pointer) {
					if method != 22 || this != unsafe.Pointer(&object) {
						t.Fatal("release changed method/object")
					}
					released++
				},
				activate: func(method uintptr, this unsafe.Pointer, target, arguments *uint16, options uint32, pid *uint32) uintptr {
					activated++
					if method != 33 || this != unsafe.Pointer(&object) || arguments != nil || options != 2 || windows.UTF16PtrToString(target) != "OpenAI.Codex_2p2nqsd0c76g0!App" {
						t.Fatal("activation changed target/arguments/options")
					}
					if mode == "activate" {
						return 0x80004005
					}
					if mode != "pid" {
						*pid = 123
					}
					return 0
				},
			}
			pid, err := activatePackagedApplication(ctx, "OpenAI.Codex_2p2nqsd0c76g0!App", api)
			ok := mode == "ok" || mode == "initialized"
			if (err == nil) != ok || ok && pid != 123 {
				t.Fatal(pid, err)
			}
			wantRelease := 1
			if mode == "init" || mode == "create" || mode == "empty" {
				wantRelease = 0
			}
			if released != wantRelease {
				t.Fatal("release", released)
			}
			if mode == "init" && initialized != 0 || mode != "init" && initialized != 1 {
				t.Fatal("COM apartment lifetime", initialized)
			}
			if (mode == "cancel" || wantRelease == 0) && activated != 0 {
				t.Fatal("activation before admission")
			}
		})
	}
}

func TestPackagedActivationRejectsForeignArgumentsBeforeCOM(t *testing.T) {
	for _, app := range []string{"", "claude.exe", "OpenAI.Codex_2p2nqsd0c76g0!App --task", "OpenAI.Codex_2p2nqsd0c76g0!../App", "bad!App", "OpenAI.Codex_2p2nqsd0c76g0!App\x00task"} {
		api := packagedActivationCalls{initialize: func() error { t.Fatal("COM entered for malformed target"); return nil }}
		if _, err := activatePackagedApplication(context.Background(), app, api); err == nil {
			t.Fatal("accepted", app)
		}
	}
}
