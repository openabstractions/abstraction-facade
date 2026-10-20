package packaged

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCurrentRegisteredCodexFiles(t *testing.T) {
	if os.Getenv("OA_CODEX_DESKTOP_READONLY") != "1" {
		t.Skip("explicit current registered-package object check")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, relative := range []string{"app/ChatGPT.exe", "app/resources/codex.exe"} {
		image, err := OpenImage(ctx, "OpenAI.Codex_2p2nqsd0c76g0", relative)
		if err != nil {
			t.Fatal(relative, err)
		}
		if err := image.Check(ctx); err != nil {
			image.Close()
			t.Fatal(relative, err)
		}
		var header [2]byte
		if _, err := image.File().ReadAt(header[:], 0); err != nil || string(header[:]) != "MZ" {
			image.Close()
			t.Fatal("native PE read", relative, header, err)
		}
		if image.FileKey() == "" || image.FileID().IsDir() || image.FileID().Links() != 1 {
			image.Close()
			t.Fatal("missing ordinary held identity", relative)
		}
		matched, ok, err := MatchImage(ctx, "OpenAI.Codex_2p2nqsd0c76g0", relative, image.Program())
		if err != nil || !ok || matched.FileKey() != image.FileKey() {
			image.Close()
			t.Fatal("canonical locator match", ok, err)
		}
		if err := matched.Close(); err != nil {
			image.Close()
			t.Fatal(err)
		}
		if other, ok, err := MatchImage(ctx, "OpenAI.Codex_2p2nqsd0c76g0", relative, "relative-untrusted-candidate"); err != nil || ok || other != nil {
			image.Close()
			t.Fatal("nonlocator candidate was opened", ok, err)
		}
		if err := image.Close(); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("actual registered GUI/CLI open/check/canonical object read PASS; no vendor command executed")
}

func TestImageHoldsRootAndEveryIntermediateNamespace(t *testing.T) {
	root := filepath.Join(t.TempDir(), "registered")
	leaf := filepath.Join(root, "app", "resources", "cli.exe")
	if err := os.MkdirAll(filepath.Dir(leaf), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leaf, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	attempted := 0
	image, err := openImageAfterHold(context.Background(), Registration{Path: root}, "app/resources/cli.exe", func(dir string) {
		attempted++
		if err := os.Rename(dir, dir+".moved"); err == nil {
			t.Errorf("component renamed during open: %s", dir)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer image.Close()
	if attempted != 3 {
		t.Fatalf("held component callbacks %d", attempted)
	}
	for _, dir := range []string{root, filepath.Join(root, "app"), filepath.Join(root, "app", "resources")} {
		if err := os.Rename(dir, dir+".moved"); err == nil {
			t.Fatalf("held directory renamed: %s", dir)
		}
	}
	if err := os.WriteFile(leaf, []byte("changed"), 0600); err == nil {
		t.Fatal("held executable rewritten")
	}
	if err := os.Rename(leaf, leaf+".moved"); err == nil {
		t.Fatal("held executable renamed")
	}
	if err := os.Remove(leaf); err == nil {
		t.Fatal("held executable removed")
	}
	if err := image.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root, root+".moved"); err != nil {
		t.Fatalf("close did not release namespace: %v", err)
	}
}
