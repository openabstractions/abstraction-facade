package packaged

import (
	"errors"
	"testing"
)

// Only a main package inside the OS package root is admitted: a package
// registered in development mode from a loose folder, one on another volume
// and a resource package are refused.
func TestInstalledImageNeedsTheOSPackageRoot(t *testing.T) {
	root := `C:\Program Files\WindowsApps`
	if err := underPackageRoot(root, root+`\Claude_1.0.0.0_x64__pzs8sxrjxfjjc`); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		`C:\Users\dev\src\claude-loose`,
		`D:\WindowsApps\Claude_1.0.0.0_x64__pzs8sxrjxfjjc`,
		root,
		root + `\..\Claude_1.0.0.0_x64__pzs8sxrjxfjjc`,
		root + `\Claude_1.0.0.0_x64__pzs8sxrjxfjjc\app`,
	} {
		if underPackageRoot(root, path) == nil {
			t.Fatalf("%s was admitted", path)
		}
	}
	for _, rel := range []string{"../x.exe", `..\x.exe`, `C:\x.exe`, "/x.exe", "app/../../x.exe"} {
		if _, err := imageParts(rel); err == nil {
			t.Fatalf("%s left the package", rel)
		}
	}
	if !mainPackage("Claude_1.0.0.0_x64__pzs8sxrjxfjjc") || mainPackage("Claude_1.0.0.0_neutral_split.scale-200_pzs8sxrjxfjjc") || mainPackage("Claude_1.0.0.0_neutral_~_pzs8sxrjxfjjc") {
		t.Fatal("main package filter")
	}
}

// The real Claude or Codex program is held from WindowsApps, read only.
func TestOpenInstalledImageHoldsAnInstalledProgram(t *testing.T) {
	for _, c := range []struct{ family, program string }{
		{"Claude_pzs8sxrjxfjjc", "app/claude.exe"},
		{"OpenAI.Codex_2p2nqsd0c76g0", "app/resources/codex.exe"},
	} {
		image, err := OpenInstalledImage(t.Context(), c.family, c.program)
		if errors.Is(err, ErrNotRegistered) {
			continue
		}
		if err != nil {
			t.Fatal(c.family, err)
		}
		defer image.Close()
		_, volumeRoot, err := packageRoot()
		if err != nil {
			t.Fatal(err)
		}
		held, err := heldVolumePath(image.holds[0])
		if err != nil || underPackageRoot(volumeRoot, held) != nil {
			t.Fatalf("held root %s under %s: %v", held, volumeRoot, err)
		}
		t.Logf("held %s", image.Program())
		return
	}
	t.Skip("no Claude or Codex package installed for this account")
}
