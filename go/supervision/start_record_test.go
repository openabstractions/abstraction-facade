package supervision

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The backstop and the prune act only on the occurrence that still owns the
// record; a successor behind the same launcher is never stopped for its
// predecessor. A stop request an earlier version left goes with the record.
func TestStartRecordSuccessorBehindSameLauncherIsKept(t *testing.T) {
	dir := t.TempDir()
	path, leftover := filepath.Join(dir, "comfyui.json"), filepath.Join(dir, "comfyui.stop")
	launcher := StartProcess{PID: 42, Created: "90"}
	previous := StartRecord{Application: "comfyui", Processes: []StartProcess{launcher, {PID: 43, Created: "91"}}}
	next := StartRecord{Application: "comfyui", Processes: []StartProcess{launcher, {PID: 43, Created: "99"}}}
	if err := PublishStartRecord(path, previous, func(StartProcess) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leftover, []byte(`{"v":2,"requested_unix_ms":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateStartRecord(path, previous, next); err != nil {
		t.Fatal(err)
	}
	if err := UpdateStartRecord(path, previous, previous); !errors.Is(err, ErrStartChanged) {
		t.Fatalf("stale update got %v", err)
	}
	if err := ForceStopStartRecord(t.Context(), path, previous, func([]StartProcess) {
		t.Fatal("a stale force-stop reached the shared launcher")
	}); !errors.Is(err, ErrStartChanged) {
		t.Fatalf("stale force-stop got %v", err)
	}
	var stopped StartRecord
	if err := ForceStopStartRecord(t.Context(), path, next, func(processes []StartProcess) {
		stopped.Processes = processes
	}); err != nil || stopped.Occurrence() != next.Occurrence() {
		t.Fatalf("current force-stop: %+v, %v", stopped, err)
	}
	if err := PruneStartRecord(t.Context(), path, previous, nil); !errors.Is(err, ErrStartChanged) {
		t.Fatalf("stale prune got %v", err)
	}
	if got, ok := ReadStartRecord(path, next.Application); !ok || got.Occurrence() != next.Occurrence() {
		t.Fatalf("successor state changed: %+v", got)
	}
	if err := PruneStartRecord(t.Context(), path, next, func(StartProcess) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadStartRecord(path, next.Application); !ok {
		t.Fatal("a live cohort's record was pruned")
	}
	if err := PruneStartRecord(t.Context(), path, next, nil); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{path, leftover} {
		if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s stayed: %v", gone, err)
		}
	}
}
