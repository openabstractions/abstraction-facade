package supervision

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// imageLoadChild loads dbghelp.dll by name and prints the file the loader
// chose, or the load error.
func imageLoadChild() {
	module, err := windows.LoadLibraryEx("dbghelp.dll", 0, 0)
	if err != nil {
		fmt.Printf("dbghelp=error:%v\n", err)
		os.Exit(0)
	}
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	n, _ := windows.GetModuleFileName(module, &buffer[0], uint32(len(buffer)))
	fmt.Printf("dbghelp=%s\n", windows.UTF16ToString(buffer[:n]))
	os.Exit(0)
}

// TestContainedStartPrefersSystemImages: a contained program resolves
// dbghelp.dll in System32 although a planted dbghelp.dll lies beside it.
func TestContainedStartPrefersSystemImages(t *testing.T) {
	if os.Getenv(containerSecurityProbeOptIn) != "1" {
		if os.Getenv("OA_SUPERVISION_IMAGE_LOAD") != "" {
			t.Fatalf("refusing the image load child without %s=1", containerSecurityProbeOptIn)
		}
		t.Skipf("sandbox security probes need %s=1", containerSecurityProbeOptIn)
	}
	if os.Getenv("OA_SUPERVISION_IMAGE_LOAD") == "1" {
		imageLoadChild()
	}
	sid := testContainer(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(bin, "child.exe")
	if err := os.WriteFile(child, data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "dbghelp.dll"), []byte("MZ planted"), 0o600); err != nil {
		t.Fatal(err)
	}
	grantRead(t, bin, sid)
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer outR.Close()
	p, err := Start(context.Background(), Options{
		Executable: child, Args: []string{"-test.run=^TestContainedStartPrefersSystemImages$"}, Dir: bin,
		Env: append(os.Environ(), "OA_SUPERVISION_IMAGE_LOAD=1"), Stdout: outW,
		ForceTimeout: 5 * time.Second, Container: sid.String(), PreferSystemImages: true,
	})
	outW.Close()
	if err != nil {
		t.Fatal(err)
	}
	output, _ := io.ReadAll(outR)
	p.Wait()
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	want := "dbghelp=" + strings.ToLower(filepath.Join(system, "dbghelp.dll"))
	if got := strings.ToLower(strings.TrimSpace(string(output))); !strings.Contains(got, want) {
		t.Fatalf("the contained program loaded %q, want %q", got, want)
	}
}

// TestContainedStartPassesSystemImagePolicy: a contained start that asks for
// it passes the prefer-System32 image load policy and an uncontained one
// passes none.
func TestContainedStartPassesSystemImagePolicy(t *testing.T) {
	if policy, ok := imageLoadPolicy(Options{Container: "S-1-15-2-1-2-3-4-5-6-7", PreferSystemImages: true}); !ok || policy != 1<<60 {
		t.Fatalf("a contained start passes policy %#x, %v", policy, ok)
	}
	if policy, ok := imageLoadPolicy(Options{PreferSystemImages: true}); ok || policy != 0 {
		t.Fatalf("an uncontained start passes policy %#x", policy)
	}
}

// TestEngineStartPassesNoImagePolicy: a contained engine start leaves the
// image load order alone, so the engine's own runtime DLLs load.
func TestEngineStartPassesNoImagePolicy(t *testing.T) {
	if policy, ok := imageLoadPolicy(Options{Container: "S-1-15-2-1-2-3-4-5-6-7"}); ok || policy != 0 {
		t.Fatalf("an engine start passes policy %#x", policy)
	}
}
