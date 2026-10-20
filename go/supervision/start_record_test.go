package supervision

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStartRecordSuccessorBehindSameLauncherKeepsItsStop(t *testing.T) {
	dir := t.TempDir()
	path, stop := filepath.Join(dir, "comfyui.json"), filepath.Join(dir, "comfyui.stop")
	launcher := StartProcess{PID: 42, Created: "90"}
	previous := StartRecord{Application: "comfyui", Processes: []StartProcess{launcher, {PID: 43, Created: "91"}}}
	next := StartRecord{Application: "comfyui", Processes: []StartProcess{launcher, {PID: 43, Created: "99"}}}
	if err := PublishStartRecord(path, previous, func(StartProcess) bool { return false }); err != nil {
		t.Fatal(err)
	}
	legacy := []byte(`{"v":1,"requested_unix_ms":9999999999999,"pids":[43]}`)
	if err := os.WriteFile(stop, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RequestStartStop(t.Context(), path, stop, previous, StartProcess{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := UpdateStartRecord(path, previous, next); err != nil {
		t.Fatal(err)
	}
	if HasStartStopRequest(stop, next) {
		t.Fatal("the prior cohort's request was admitted for the successor")
	}
	refuseForce := func(record StartRecord) {
		t.Helper()
		err := ForceStopStartRecord(t.Context(), path, stop, record, func([]StartProcess) {
			t.Fatal("a stale or unrequested force-stop reached the shared launcher")
		})
		if !errors.Is(err, ErrStartChanged) {
			t.Fatalf("force-stop got %v", err)
		}
	}
	refuseForce(next)
	refuseForce(previous)
	if _, err := RequestStartStop(t.Context(), path, stop, next, StartProcess{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := UpdateStartRecord(path, previous, previous); !errors.Is(err, ErrStartChanged) {
		t.Fatalf("stale update got %v", err)
	}
	if _, err := RequestStartStop(t.Context(), path, stop, previous, StartProcess{}, time.Now()); !errors.Is(err, ErrStartChanged) {
		t.Fatalf("stale stop got %v", err)
	}
	refuseForce(previous)
	var stopped StartRecord
	if err := ForceStopStartRecord(t.Context(), path, stop, next, func(processes []StartProcess) {
		stopped.Processes = processes
	}); err != nil || stopped.Occurrence() != next.Occurrence() {
		t.Fatalf("current force-stop: %+v, %v", stopped, err)
	}
	if err := PruneStartRecord(t.Context(), path, stop, previous, nil); !errors.Is(err, ErrStartChanged) {
		t.Fatalf("stale prune got %v", err)
	}
	if got, ok := ReadStartRecord(path, next.Application); !ok || got.Occurrence() != next.Occurrence() || !HasStartStopRequest(stop, next) {
		t.Fatalf("successor state changed: %+v", got)
	}
}
