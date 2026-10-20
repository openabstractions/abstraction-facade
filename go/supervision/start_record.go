package supervision

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"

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

// ForceStopStartRecord runs the stop backstop only while the complete
// selected cohort still owns the record. The caller verifies the native
// process creation times before terminating any process.
func ForceStopStartRecord(ctx context.Context, path string, selected StartRecord, stop func([]StartProcess)) error {
	return withStartRecord(ctx, path, selected, func(record StartRecord) error {
		stop(record.Processes)
		return nil
	})
}

// PruneStartRecord removes only the selected occurrence's record. The
// optional liveness check runs under the same lock as all publishers. A stop
// request an earlier version left beside the record (<application>.stop) goes
// with it: OA repairs its own folder.
func PruneStartRecord(ctx context.Context, path string, selected StartRecord, alive func(StartProcess) bool) error {
	return withStartRecord(ctx, path, selected, func(record StartRecord) error {
		if alive != nil {
			for _, process := range record.Processes {
				if alive(process) {
					return nil
				}
			}
		}
		if err := os.Remove(strings.TrimSuffix(path, ".json") + ".stop"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return os.Remove(path)
	})
}
