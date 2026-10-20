package programfiles

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	cas "github.com/openabstractions/abstraction-cas/go"
	"github.com/openabstractions/abstraction-identity/fileid"
)

// A connector holds its record folder with HoldDirectory and changes the
// record through the held folder (CAS-HELD-LOCK).
func TestHoldDirectoryHandleChangesARecordInTheHeldFolder(t *testing.T) {
	ctx := context.Background()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hold, err := HoldDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Release()
	folder, err := hold.Handle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	want, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := folder.File().Stat(); err != nil || !os.SameFile(got, want) {
		t.Fatalf("handle is not the held folder: %v", err)
	}
	for _, value := range []string{`{"phase":"approved"}`, `{"phase":"closed"}`} {
		if err := cas.ChangeLimitAt(ctx, folder, "record.json", 1<<10, func([]byte) ([]byte, error) {
			return []byte(value), nil
		}); err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "record.json")); err != nil || string(raw) != value {
			t.Fatalf("record after change: %s %v", raw, err)
		}
	}
	if err := hold.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Handle(ctx); !errors.Is(err, fileid.ErrNoFile) {
		t.Fatalf("released Hold answered %v, want fileid.ErrNoFile", err)
	}
	if _, err := (*Hold)(nil).Handle(ctx); !errors.Is(err, fileid.ErrNoFile) {
		t.Fatalf("nil Hold answered %v, want fileid.ErrNoFile", err)
	}
	if raw, err := cas.ReadLimitAt(ctx, folder, "record.json", 1<<10); err != nil || string(raw) != `{"phase":"closed"}` {
		t.Fatalf("the returned handle outlives the Hold: %s %v", raw, err)
	}
}
