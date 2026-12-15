package programfiles

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"strings"
	"time"
)

// How LaunchPlaced proves one placed file, chosen from its held handle:
//   - a sealed binding (meta.sealed) is proved by its record line, which
//     carries the journal ID beside the USN, wherever the file lies;
//   - an unsealed file that passes the trusted-in-place check is proved by
//     its metadata record line;
//   - an unsealed file in a folder others can write, and an unsealed file
//     whose volume keeps no change journal (FAT, exFAT), is hashed through
//     its held handle alongside the load, at low I/O priority: the Hold's
//     Proved answers when that hash ends;
//   - any other file, and a file whose record line differs, is hashed in
//     full before the Hold is returned.
type placedProof int

const (
	byRecord placedProof = iota
	beforeLoad
	alongside
)

// unprovedMark stands in a record line's USN field for a file whose hash
// runs alongside its load and has not answered; no meta matches it.
const unprovedMark = "unproved"

// sealedLine is a sealed file's record line: its metadata line with the
// journal ID beside the USN.
func sealedLine(path string, m meta, sha string) string {
	return fmt.Sprintf("%s\t%x\t%x\t%d\t%d\t%d\t%d/%x\t%s", path, m.volume, m.id, m.size, m.write, m.change, m.usn, m.journal, sha)
}

// unprovedLine is the record line of a file whose hash has not answered.
func unprovedLine(path string, m meta, sha string) string {
	return fmt.Sprintf("%s\t%x\t%x\t%d\t%d\t%d\t%s\t%s", path, m.volume, m.id, m.size, m.write, m.change, unprovedMark, sha)
}

// placedLine is the record line a full hash of a file with metadata m
// writes.
func placedLine(path string, m meta, sha string) string {
	if m.sealed() {
		return sealedLine(path, m, sha)
	}
	return metaLine(path, m, sha)
}

// placedHeader is a placed record body's first lines.
func placedHeader(pin string, id rootID) string {
	return fmt.Sprintf("pin\t%s\nroot\t%s\nvolume\t%x\n", pin, id.final, id.volume)
}

// placedBody is a placed record body with the lines given.
func placedBody(pin string, id rootID, lines []string) []byte {
	var b strings.Builder
	//unchecked: strings.Builder writes never fail
	b.WriteString(placedHeader(pin, id))
	for _, l := range lines {
		//unchecked: strings.Builder writes never fail
		b.WriteString(l + "\n")
	}
	return []byte(b.String())
}

// placedLines splits a placed record body into its file lines, nil when its
// header is not pin and id's or it names another count of files.
func placedLines(body []byte, pin string, id rootID, n int) []string {
	rest, ok := bytes.CutPrefix(body, []byte(placedHeader(pin, id)))
	if !ok {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(string(rest), "\n"), "\n")
	if len(lines) != n {
		return nil
	}
	return lines
}

// lineProves reports whether a recorded line proves the file with metadata
// m: a sealed file by its sealed line, an unsealed trusted file with a
// stable ID by its metadata line with every USN read. A trusted sealed file's metadata line
// from before the journal ID was recorded proves it too.
func lineProves(line, path string, m meta, sha string, trusted bool) bool {
	switch {
	case m.sealed() && line == sealedLine(path, m, sha):
		return true
	case trusted && m.usnOK && m.id != [16]byte{} && (line == metaLine(path, m, sha) || line == sealedLine(path, m, sha)):
		return true
	}
	return false
}

// placedRecord reads the record's file lines for t, nil when there is none
// in a trusted state folder for this pin.
func (v *Verifier) placedRecord(t Tree, pin string, id rootID) []string {
	state, rel := v.stateFor(t.Record)
	data, err := state.read(rel)
	if err != nil {
		return nil
	}
	_, body, ok := parseRecord(data)
	if !ok {
		return nil
	}
	return placedLines(body, pin, id, len(t.Manifest.Files))
}

// placedBroken is the path a broken mark names when every file line it
// keeps describes the held files as they are now.
func (v *Verifier) placedBroken(t Tree, pin string, id rootID, metas []meta) (string, bool) {
	state, rel := v.stateFor(t.Record)
	data, err := state.read(rel + brokenSuffix)
	if err != nil {
		return "", false
	}
	line, body, ok := bytes.Cut(data, []byte("\n"))
	path, found := bytes.CutPrefix(line, []byte("broken\t"))
	lines := placedLines(body, pin, id, len(metas))
	if !ok || !found || lines == nil {
		return "", false
	}
	for i, f := range t.Manifest.Files {
		if lines[i] != sealedLine(f.Path, metas[i], f.SHA256) && lines[i] != metaLine(f.Path, metas[i], f.SHA256) {
			return "", false
		}
	}
	return string(path), true
}

// writePlaced writes the placed record with lines, logging a failure: the
// files are proved, and an unwritten record only means the next launch
// hashes them again.
func (v *Verifier) writePlaced(ctx context.Context, t Tree, pin string, id rootID, lines []string) {
	state, rel := v.stateFor(t.Record)
	err := state.write(ctx, rel, encodeRecord(placedBody(pin, id, lines), time.Now()))
	if err == nil {
		err = state.remove(rel + brokenSuffix)
	}
	if err != nil {
		log.Printf("programfiles: %s proved; its check record was not written: %v", t.Name, err)
	}
}

// proofAlongside is a hash of placed files that runs while their engine
// loads.
type proofAlongside struct {
	done   chan struct{}
	err    error
	cancel context.CancelFunc
}

// startAlongside hashes the files at indices through their held handles at
// low I/O priority. When every file matches it writes the record with the
// lines of all files.
func (v *Verifier) startAlongside(ctx context.Context, t Tree, o *opened, indices []int, pin string, id rootID, metas []meta) *proofAlongside {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	p := &proofAlongside{done: make(chan struct{}), cancel: cancel}
	for _, i := range indices {
		o.files[i].lowPriority()
	}
	go func() {
		defer close(p.done)
		if v.hashPause != nil {
			for _, i := range indices {
				v.hashPause(ctx, t.Manifest.Files[i].Path)
			}
			if err := ctx.Err(); err != nil {
				p.err = err
				log.Printf("programfiles: %s: the proof alongside its load stopped: %v", t.Name, err)
				return
			}
		}
		if _, err := v.hashSome(ctx, t, o, indices); err != nil {
			p.err = err
			log.Printf("programfiles: %s: the proof alongside its load failed: %v", t.Name, err)
			return
		}
		defer v.lock(t.Record)()
		lines := make([]string, len(metas))
		for i, f := range t.Manifest.Files {
			lines[i] = placedLine(f.Path, metas[i], f.SHA256)
		}
		v.writePlaced(ctx, t, pin, id, lines)
	}()
	return p
}

// Proving reports whether a proof of this Hold's files runs alongside their
// load: Proved then waits for its answer.
func (h *Hold) Proving() bool { return h != nil && h.proof != nil }

// Proved waits for the proof that runs alongside the load and answers its
// error: a *MismatchError when a file's bytes differ from its SHA-256, an
// *UnreadableError when they could not be read to the end. It answers nil at
// once when no proof runs alongside, and ctx's error when ctx ends first.
// The caller holds the end of every answer that read the files until
// Proved answers nil.
func (h *Hold) Proved(ctx context.Context) error {
	if !h.Proving() {
		return nil
	}
	select {
	case <-h.proof.done:
		return h.proof.err
	case <-ctx.Done():
		return ctx.Err()
	}
}
