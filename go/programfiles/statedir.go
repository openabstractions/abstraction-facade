package programfiles

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/openabstractions/abstraction-identity/fileid"
)

// A stateDir is the folder a record lives in, opened once by handle after
// its check; every record below it is read, written and removed relative
// to that handle, and the full path is never resolved again (Decision 2,
// amendment 1d). When the folder fails its check, err says why, and the
// verifier leaves its records alone.
type stateDir struct {
	slot string
	h    stateHandle
	err  error
}

// stateFor is the state folder of record and the record's path relative to
// it: Options.StateRoot when record lies below it, else the record's own
// folder. Each folder is opened and checked once per Verifier.
func (v *Verifier) stateFor(record string) (*stateDir, string) {
	abs, err := filepath.Abs(record)
	if err != nil {
		return &stateDir{err: err}, filepath.Base(record)
	}
	root, rel := filepath.Dir(abs), filepath.Base(abs)
	if v.stateRoot != "" {
		configured, err := filepath.Abs(v.stateRoot)
		if err != nil {
			return &stateDir{err: err}, rel
		}
		if below, ok := stateRecordBelow(configured, root, rel); ok {
			root, rel = configured, below
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	// A subsequent use of the same locator stays on the held directory
	// even after that directory's former name is given to another one.
	if s, ok := v.states[root]; ok {
		return s, rel
	}
	slot := stateDirectorySlot(root)
	if slot != "" {
		for _, s := range v.states {
			if s.slot == slot {
				v.states[root] = s
				return s, rel
			}
		}
	}
	s := &stateDir{}
	if v.trustState != nil {
		s.err = v.trustState(root)
	}
	if s.err == nil {
		s.h, s.slot, s.err = openState(root)
	}
	if s.err != nil {
		s.err = fmt.Errorf("enginefiles: the state folder %s proves no record across processes: %w", root, s.err)
	}
	v.states[root] = s
	return s, rel
}

// stateRecordBelow retains the requested record components for the held
// directory walk. An exact ancestor spelling selects the configured slot
// even before it exists. Other spellings must name the same directory.
func stateRecordBelow(root, parent, name string) (string, bool) {
	type candidate struct{ dir, rel string }
	var aliases []candidate
	for {
		if parent == root {
			return name, true
		}
		aliases = append(aliases, candidate{parent, name})
		above := filepath.Dir(parent)
		if above == parent {
			break
		}
		name, parent = filepath.Join(filepath.Base(parent), name), above
	}
	ctx := context.Background()
	options := fileid.Options{Links: fileid.RefuseLinks}
	identity, err := fileid.Resolve(ctx, fileid.Self, root, options)
	if err != nil || !identity.IsDir() {
		return "", false
	}
	for _, alias := range aliases {
		if id, err := fileid.Resolve(ctx, fileid.Self, alias.dir, options); err == nil && id.Equal(identity) {
			return alias.rel, true
		}
	}
	return "", false
}

// A slot combines the parent directory's identity with its native leaf
// rule. This keeps aliases on one hold while distinguishing native twins.
func stateDirectorySlot(root string) string {
	ctx := context.Background()
	parent, err := fileid.Resolve(ctx, fileid.Self, filepath.Dir(root), fileid.Options{Links: fileid.RefuseLinks})
	if err != nil {
		return ""
	}
	leaf, err := fileid.ResolveLeaf(ctx, fileid.Self, root)
	if err != nil || !leaf.Folder().Equal(parent) {
		return ""
	}
	return leaf.Key()
}

// read reads a record below the trusted state folder.
func (s *stateDir) read(rel string) ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	return readRelative(s.h, rel, recordLimit)
}

// write replaces a record atomically, relative to the trusted state folder.
// An untrusted folder gets nothing: no read trusts a record there, and a
// write by path could follow a link another principal planted.
func (s *stateDir) write(ctx context.Context, rel string, data []byte) error {
	if s.err != nil {
		return nil
	}
	return writeRelative(ctx, s.h, rel, data)
}

// remove deletes a record in the trusted state folder; a missing one is no
// error, and an untrusted folder is left alone.
func (s *stateDir) remove(rel string) error {
	if s.err != nil {
		return nil
	}
	return removeRelative(s.h, rel)
}

// StateProblem is why records in the state folder of record prove nothing
// across processes, or nil when they do. A provider logs it once per start.
func (v *Verifier) StateProblem(record string) error {
	s, _ := v.stateFor(record)
	return s.err
}
