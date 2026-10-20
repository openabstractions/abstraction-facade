package supervision

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	cas "github.com/openabstractions/abstraction-cas/go"
)

// The connector and Panel share one stable CAS lock on the start record.
const startRecordLimit = 16 << 10

var ErrStartChanged = errors.New("the application start occurrence changed")

type StartProcess struct {
	PID     int    `json:"pid"`
	Created string `json:"created"`
}

func (p StartProcess) Occurrence() string { return strconv.Itoa(p.PID) + ":" + p.Created }

type StartRecord struct {
	V             int            `json:"v"`
	Application   string         `json:"application"`
	Title         string         `json:"title"`
	StartedUnixMs int64          `json:"started_unix_ms"`
	Port          int            `json:"port,omitempty"`
	Processes     []StartProcess `json:"processes"`
}

func (r StartRecord) Occurrence() string {
	parts := make([]string, len(r.Processes))
	for i, process := range r.Processes {
		parts[i] = process.Occurrence()
	}
	return strings.Join(parts, "|")
}

type startStopRequest struct {
	V               int            `json:"v"`
	RequestedUnixMs int64          `json:"requested_unix_ms"`
	Launcher        StartProcess   `json:"launcher"`
	Occurrence      string         `json:"occurrence"`
	Processes       []StartProcess `json:"processes"`
}

func decodeStartRecord(raw []byte, application string) (StartRecord, bool) {
	var record StartRecord
	if json.Unmarshal(raw, &record) != nil || record.V != 1 || record.Application != application || !validStartRecord(record) {
		return StartRecord{}, false
	}
	return record, true
}

func validStartRecord(record StartRecord) bool {
	if record.Application == "" || len(record.Processes) == 0 || len(record.Processes) > 8 {
		return false
	}
	seen := make(map[int]bool, len(record.Processes))
	for _, process := range record.Processes {
		created, err := strconv.ParseUint(process.Created, 10, 64)
		if process.PID <= 0 || seen[process.PID] || err != nil || created == 0 || strconv.FormatUint(created, 10) != process.Created {
			return false
		}
		seen[process.PID] = true
	}
	return true
}

func ReadStartRecord(path, application string) (StartRecord, bool) {
	raw, err := cas.ReadLimit(path, startRecordLimit)
	if err != nil {
		return StartRecord{}, false
	}
	return decodeStartRecord(raw, application)
}

func PublishStartRecord(path string, record StartRecord, alive func(StartProcess) bool) error {
	record.V = 1
	raw, err := json.Marshal(record)
	if err != nil || !validStartRecord(record) || alive == nil {
		return errors.New("invalid application start record")
	}
	return cas.ChangeLimit(path, startRecordLimit, func(previous []byte) ([]byte, error) {
		if existing, ok := decodeStartRecord(previous, record.Application); ok && existing.Occurrence() != record.Occurrence() {
			for _, process := range existing.Processes {
				if alive(process) {
					return nil, ErrStartChanged
				}
			}
		}
		return raw, nil
	})
}

// UpdateStartRecord extends a known launch record as its listener is proved.
func UpdateStartRecord(path string, previous, next StartRecord) error {
	if !validStartRecord(previous) || !validStartRecord(next) ||
		previous.Application != next.Application || previous.Processes[0] != next.Processes[0] {
		return ErrStartChanged
	}
	next.V = 1
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return cas.ChangeLimit(path, startRecordLimit, func(current []byte) ([]byte, error) {
		record, ok := decodeStartRecord(current, previous.Application)
		if !ok || record.Occurrence() != previous.Occurrence() {
			return nil, ErrStartChanged
		}
		return raw, nil
	})
}

func withStartRecord(ctx context.Context, path string, selected StartRecord, apply func(StartRecord) error) error {
	unlock, err := cas.LockContext(ctx, path, false)
	if err != nil {
		return err
	}
	defer unlock()
	raw, err := cas.ReadLimitContext(ctx, path, startRecordLimit)
	if err != nil {
		return err
	}
	record, ok := decodeStartRecord(raw, selected.Application)
	if !ok || record.Occurrence() != selected.Occurrence() {
		return ErrStartChanged
	}
	return apply(record)
}

// RequestStartStop targets either the current occurrence's whole recorded
// tree (target is zero) or its exact recorded listener.
func RequestStartStop(ctx context.Context, path, stopPath string, selected StartRecord, target StartProcess, now time.Time) (record StartRecord, err error) {
	err = withStartRecord(ctx, path, selected, func(current StartRecord) error {
		targets := current.Processes
		if target != (StartProcess{}) {
			targets = nil
			for _, process := range current.Processes {
				if process == target {
					targets = []StartProcess{target}
					break
				}
			}
			if targets == nil {
				return ErrStartChanged
			}
		}
		raw, err := json.Marshal(startStopRequest{V: 2, RequestedUnixMs: now.UnixMilli(),
			Launcher: current.Processes[0], Occurrence: current.Occurrence(), Processes: targets})
		if err != nil {
			return err
		}
		if err := cas.ReplaceLimit(stopPath, startRecordLimit, raw); err != nil {
			return err
		}
		record = current
		return nil
	})
	return
}

func HasStartStopRequest(path string, selected StartRecord) bool {
	raw, err := cas.ReadLimit(path, startRecordLimit)
	var request startStopRequest
	return err == nil && len(selected.Processes) > 0 && json.Unmarshal(raw, &request) == nil &&
		request.V == 2 && request.Launcher == selected.Processes[0] && request.Occurrence == selected.Occurrence()
}

// ForceStopStartRecord runs a delayed stop only while the complete selected
// cohort and its stop request still own the record. The caller verifies the
// native process creation times before terminating any process.
func ForceStopStartRecord(ctx context.Context, path, stopPath string, selected StartRecord, stop func([]StartProcess)) error {
	return withStartRecord(ctx, path, selected, func(record StartRecord) error {
		if !HasStartStopRequest(stopPath, record) {
			return ErrStartChanged
		}
		stop(record.Processes)
		return nil
	})
}

// PruneStartRecord removes only the selected occurrence and its own request.
// The optional liveness check runs under the same lock as all publishers.
func PruneStartRecord(ctx context.Context, path, stopPath string, selected StartRecord, alive func(StartProcess) bool) error {
	return withStartRecord(ctx, path, selected, func(record StartRecord) error {
		if alive != nil {
			for _, process := range record.Processes {
				if alive(process) {
					return nil
				}
			}
		}
		if HasStartStopRequest(stopPath, record) {
			if err := os.Remove(stopPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return os.Remove(path)
	})
}
