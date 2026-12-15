package readyhint

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// The ready files of a test lie in the test's own folder. A start removes the
// files of an endpoint whose recorded runtime is proven ended, and keeps the
// files of a live runtime, of a kept endpoint, of a record it cannot read, of
// any other name and of a link. A runtime that ends removes its own.
func TestReadyFilesOfEndedRuntimesAreRemoved(t *testing.T) {
	ctx := t.Context()
	account, err := windows.KnownFolderPath(windows.FOLDERID_Profile, windows.KF_FLAG_DEFAULT)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := runtimeReadyFolder()
	if err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(account, "AppData", "Local", "openabstractions")
	if strings.HasPrefix(strings.ToLower(folder), strings.ToLower(own)+`\`) {
		t.Fatalf("the test's ready files go to the account's own folder %s", folder)
	}
	const live, kept, ended, unreadable = `\\.\pipe\oa-ready-live`, `\\.\pipe\oa-ready-kept`, `\\.\pipe\oa-ready-ended`, `\\.\pipe\oa-ready-unreadable`
	for _, endpoint := range []string{live, kept, ended, unreadable} {
		if err := PublishRuntimeReady(ctx, endpoint); err != nil {
			t.Fatal(err)
		}
	}
	channel := func(endpoint string) runtimeReadyChannel {
		t.Helper()
		c, err := runtimeReadyChannelOf(endpoint)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	// A child process that has exited is the runtime of the ended endpoint.
	child := exec.Command(os.Args[0], "-test.run=^$")
	if err := child.Run(); err != nil {
		t.Fatal(err)
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(child.Process.Pid))
	record := fmt.Sprintf("%d 1\n", child.Process.Pid)
	if err == nil {
		if created, err := processCreated(h); err == nil {
			record = fmt.Sprintf("%d %d\n", child.Process.Pid, created)
		}
		windows.CloseHandle(h)
	}
	if err := os.WriteFile(channel(ended).runtimeRecord(), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(channel(unreadable).runtimeRecord(), []byte("not a record"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(folder, "notes.runtime")
	if err := os.WriteFile(other, []byte("1 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("1 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(folder, "1-"+strings.Repeat("ab", 16)+readyRuntimeSuffix)
	linked := os.Symlink(target, link) == nil
	removed, err := RemoveEndedRuntimeReady(ctx, kept)
	if err != nil || removed != 1 {
		t.Fatalf("the start removed %d channels: %v", removed, err)
	}
	exists := func(path string) bool { _, err := os.Lstat(path); return err == nil }
	if exists(channel(ended).marker) || exists(channel(ended).runtimeRecord()) {
		t.Fatal("the ready files of the ended runtime stayed")
	}
	if exists(channel(ended).marker+".lock") || exists(channel(ended).runtimeRecord()+".lock") {
		t.Fatal("the lock files of the ended runtime's ready files stayed")
	}
	for _, endpoint := range []string{live, kept, unreadable} {
		if !exists(channel(endpoint).marker) || !exists(channel(endpoint).runtimeRecord()) {
			t.Fatalf("the ready files of %s were removed", endpoint)
		}
	}
	if !exists(other) || linked && (!exists(link) || !exists(target)) {
		t.Fatal("a file of another name or a link was removed")
	}
	// A successor recorded itself on the channel: the ending runtime leaves
	// the successor's files.
	parent, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(os.Getppid()))
	if err != nil {
		t.Fatal(err)
	}
	created, err := processCreated(parent)
	windows.CloseHandle(parent)
	if err != nil {
		t.Fatal(err)
	}
	ownRecord, err := os.ReadFile(channel(live).runtimeRecord())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(channel(live).runtimeRecord(), fmt.Appendf(nil, "%d %d\n", os.Getppid(), created), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RetireRuntimeReady(ctx, live); err != nil {
		t.Fatal(err)
	}
	if !exists(channel(live).marker) || !exists(channel(live).runtimeRecord()) {
		t.Fatal("the ending runtime removed its successor's ready files")
	}
	if err := os.WriteFile(channel(live).runtimeRecord(), ownRecord, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RetireRuntimeReady(ctx, live); err != nil {
		t.Fatal(err)
	}
	if exists(channel(live).marker) || exists(channel(live).runtimeRecord()) {
		t.Fatal("the ending runtime's own ready files stayed")
	}
}
