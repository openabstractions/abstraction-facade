package applications

import (
	"context"
	"errors"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"path/filepath"
	"testing"
)

type nameDirectory struct {
	page wire.ApplicationPage
	err  error
}

func (d nameDirectory) Observe(_ context.Context, cursor string, wait int64) (wire.ApplicationPage, error) {
	if cursor != "" || wait != 0 {
		panic("name lookup must read one fresh snapshot")
	}
	return d.page, d.err
}
func TestRegisteredApplicationProgram(t *testing.T) {
	entry := wire.ApplicationEntry{Scope: wire.ScopeLocal, Descriptor: wire.ApplicationDescriptor{Name: "registered-app", Program: filepath.Join(t.TempDir(), "actual.exe")}}
	for _, test := range []struct {
		name      string
		directory nameDirectory
		query     string
		want      string
	}{
		{"exact", nameDirectory{page: wire.ApplicationPage{Outcome: wire.ApplicationOutcomePage, Applications: []wire.ApplicationEntry{entry}}}, "registered-app", entry.Descriptor.Program},
		{"missing", nameDirectory{page: wire.ApplicationPage{Outcome: wire.ApplicationOutcomePage, Applications: []wire.ApplicationEntry{entry}}}, "other", ""},
		{"path-is-not-name", nameDirectory{page: wire.ApplicationPage{Outcome: wire.ApplicationOutcomePage, Applications: []wire.ApplicationEntry{entry}}}, entry.Descriptor.Program, ""},
		{"duplicate", nameDirectory{page: wire.ApplicationPage{Outcome: wire.ApplicationOutcomePage, Applications: []wire.ApplicationEntry{entry, entry}}}, "registered-app", ""},
		{"forbidden", nameDirectory{page: wire.ApplicationPage{Outcome: wire.ApplicationOutcomeForbidden}}, "registered-app", ""},
		{"stale", nameDirectory{page: wire.ApplicationPage{Outcome: wire.ApplicationOutcomeStale, Applications: []wire.ApplicationEntry{entry}}}, "registered-app", ""},
		{"unavailable", nameDirectory{err: errors.New("unavailable")}, "registered-app", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := RegisteredApplicationProgram(t.Context(), test.directory, test.query)
			if got != test.want || (err == nil) != (test.want != "") {
				t.Fatal(got, err)
			}
		})
	}
}
