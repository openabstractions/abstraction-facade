package programfiles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/openabstractions/abstraction-identity/fileid"
	"github.com/openabstractions/abstraction-identity/go/trustedpath"
)

// The metadata record: a header binding it to the manifest pin, the tree's
// final path and its volume, the time of the last full hash, then one line
// per file in manifest order:
// "<path>\t<volume>\t<file ID>\t<size>\t<last-write>\t<change>\t<USN>\t<SHA-256>".
// One rule for engine trees and placed model files (Decision 2 and its
// amendments, research/fast-load/PROPOSAL.md): a record in a trusted state
// folder proves the files for any provider process while every file's
// metadata, USN included, equals it. Any other header, a missing field, a
// changed pin, an unread USN or an untrusted state folder means a full hash
// and a new record.
const recordHeader = "enginefiles record v2\n"

// brokenSuffix names the mark a background re-hash leaves beside a record
// whose bytes no longer match (Decision 2, condition 5).
const brokenSuffix = ".broken"

// placedRoot is the root a placed record names in place of a tree's
// folder.
const placedRoot = "placed"

// recordLimit bounds a record read.
const recordLimit = 64 << 20

// recordBody is the record without its header and proved line.
func recordBody(t Tree, pin string, id rootID, metas []meta) []byte {
	var b bytes.Buffer
	//unchecked: bytes.Buffer writes never fail
	fmt.Fprintf(&b, "pin\t%s\nroot\t%s\nvolume\t%x\n", pin, id.final, id.volume)
	for i, f := range t.Manifest.Files {
		//unchecked: bytes.Buffer writes never fail
		b.WriteString(metaLine(f.Path, metas[i], f.SHA256))
		//unchecked: bytes.Buffer writes never fail
		b.WriteByte('\n')
	}
	return b.Bytes()
}

func encodeRecord(body []byte, proved time.Time) []byte {
	var b bytes.Buffer
	//unchecked: bytes.Buffer writes never fail
	b.WriteString(recordHeader)
	//unchecked: bytes.Buffer writes never fail
	fmt.Fprintf(&b, "proved\t%d\n", proved.Unix())
	//unchecked: bytes.Buffer writes never fail
	b.Write(body)
	return b.Bytes()
}

// parseRecord splits a record into the time of its last full hash and its
// body; ok is false for any other format.
func parseRecord(data []byte) (proved time.Time, body []byte, ok bool) {
	rest, found := bytes.CutPrefix(data, []byte(recordHeader))
	if !found {
		return time.Time{}, nil, false
	}
	line, body, found := bytes.Cut(rest, []byte("\n"))
	if !found {
		return time.Time{}, nil, false
	}
	value, found := bytes.CutPrefix(line, []byte("proved\t"))
	if !found {
		return time.Time{}, nil, false
	}
	unix, err := strconv.ParseInt(string(value), 10, 64)
	if err != nil {
		return time.Time{}, nil, false
	}
	return time.Unix(unix, 0), body, true
}

// recordOwners are the owners a state folder, and every folder and record
// in it, may have: the account, SYSTEM and Administrators.
func recordOwners() trustedpath.Owners {
	return trustedpath.Owners{Account: true, SIDs: trustedpath.MachineOwners().SIDs}
}

// recordMatches reports whether the record proves the held files by their
// metadata: it lies in a trusted state folder, is read relative to that
// folder's handle, and its body equals the files as they are, every USN
// read.
func (v *Verifier) recordMatches(t Tree, pin string, id rootID, metas []meta) bool {
	for _, m := range metas {
		if !m.usnOK {
			return false
		}
	}
	state, rel := v.stateFor(t.Record)
	data, err := state.read(rel)
	if err != nil {
		return false
	}
	_, body, ok := parseRecord(data)
	return ok && bytes.Equal(body, recordBody(t, pin, id, metas))
}

// remember writes the record after a full hash, stamped with the time, and
// clears a broken mark the hash has just disproved.
func (v *Verifier) remember(ctx context.Context, t Tree, pin string, id rootID, metas []meta) error {
	state, rel := v.stateFor(t.Record)
	if err := state.write(ctx, rel, encodeRecord(recordBody(t, pin, id, metas), time.Now())); err != nil {
		return fmt.Errorf("enginefiles: %s: writing the metadata record: %w", t.Name, err)
	}
	if err := state.remove(rel + brokenSuffix); err != nil {
		return fmt.Errorf("enginefiles: %s: clearing the broken mark: %w", t.Name, err)
	}
	return nil
}

// brokenFile is the manifest path of the file a broken mark names, when the
// mark describes the held files as they are now: the background re-hash
// found that file's bytes changed while its metadata stayed. A file
// replaced since (a repair) has other metadata and is hashed in full.
func (v *Verifier) brokenFile(t Tree, pin string, id rootID, metas []meta) (string, bool) {
	state, rel := v.stateFor(t.Record)
	data, err := state.read(rel + brokenSuffix)
	if err != nil {
		return "", false
	}
	line, body, ok := bytes.Cut(data, []byte("\n"))
	path, found := bytes.CutPrefix(line, []byte("broken\t"))
	if !ok || !found || !bytes.Equal(body, recordBody(t, pin, id, metas)) {
		return "", false
	}
	return string(path), true
}

// A Recheck is what one background re-hash of a record found.
type Recheck struct {
	// Checked is true when every file was read in full.
	Checked bool
	// Broken is the path of a file whose bytes no longer match its SHA-256
	// while its metadata is unchanged, as the record names it; empty when
	// none.
	Broken string
}

// RecordProved is when the files record proves were last hashed in full,
// and false when there is no readable record. A re-hash of the record is
// due once that time is older than RecheckRecord's olderThan.
func (v *Verifier) RecordProved(record string) (time.Time, bool) {
	state, rel := v.stateFor(record)
	data, err := state.read(rel)
	if err != nil {
		return time.Time{}, false
	}
	proved, _, ok := parseRecord(data)
	return proved, ok
}

// RecordedFile is the folder an engine tree's record names and the SHA-256
// it records for the file at path in it; ok is false for an unreadable
// record, a record of placed files or one without path. It reads the record
// as data and proves nothing about the files.
func RecordedFile(record, path string) (root, sha string, ok bool) {
	f, err := os.Open(record)
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, recordLimit))
	if err != nil {
		return "", "", false
	}
	_, body, ok := parseRecord(data)
	if !ok {
		return "", "", false
	}
	root, lines, ok := recordLines(body)
	if !ok || root == placedRoot {
		return "", "", false
	}
	for _, line := range lines {
		if line.path == path {
			return root, line.sha, true
		}
	}
	return "", "", false
}

// RecheckRecord re-hashes the files a record proves, an engine tree's or
// placed files', when its last full hash is older than olderThan (Decision
// 2, condition 5, and amendment 2). It holds the files with read sharing
// only while it reads them and never takes the proof's lock while hashing,
// so a launch is never kept waiting; cancel ctx to stop it. A record in an
// untrusted state folder, or a file whose metadata changed since the
// record, is left to the next launch's full hash. A matching set stamps the
// record anew. A mismatch replaces the record with a broken mark naming the
// file, and the next launch refuses it without hashing until the file is
// replaced.
func (v *Verifier) RecheckRecord(ctx context.Context, record string, olderThan time.Duration) (Recheck, error) {
	state, rel := v.stateFor(record)
	data, err := state.read(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || state.err != nil {
			return Recheck{}, nil
		}
		return Recheck{}, err
	}
	proved, body, ok := parseRecord(data)
	if !ok || time.Since(proved) < olderThan {
		return Recheck{}, nil
	}
	root, files, ok := recordLines(body)
	if !ok {
		return Recheck{}, nil
	}
	var nodes []*Handle
	defer func() {
		//unchecked: read-shared handles; nothing written is lost
		closeAll(nodes)
	}()
	held := make([]*Handle, len(files))
	for i, f := range files {
		path := f.path
		if root != placedRoot {
			path = filepath.Join(root, filepath.FromSlash(f.path))
		}
		folders, file, err := holdPath(filepath.FromSlash(path))
		nodes = append(nodes, folders...)
		if err != nil {
			return Recheck{}, nil
		}
		nodes = append(nodes, file)
		m, err := file.fileMeta()
		if err != nil || !m.usnOK || (f.line != metaLine(f.path, m, f.sha) && f.line != sealedLine(f.path, m, f.sha)) {
			return Recheck{}, nil
		}
		held[i] = file
	}
	broken := ""
	for i, f := range files {
		h := sha256.New()
		n, err := hashAhead(h, ctxReader{ctx, held[i]}, f.size+1)
		if err != nil {
			return Recheck{}, err
		}
		if n != f.size || hex.EncodeToString(h.Sum(nil)) != f.sha {
			broken = f.path
			break
		}
	}
	defer v.lock(record)()
	now, err := state.read(rel)
	if err != nil || !bytes.Equal(now, data) {
		// A launch replaced the record while this ran; its proof stands.
		return Recheck{Checked: true}, nil
	}
	if broken != "" {
		mark := append([]byte("broken\t"+broken+"\n"), body...)
		if err := state.write(ctx, rel+brokenSuffix, mark); err != nil {
			return Recheck{Checked: true, Broken: broken}, err
		}
		return Recheck{Checked: true, Broken: broken}, state.remove(rel)
	}
	return Recheck{Checked: true}, state.write(ctx, rel, encodeRecord(body, time.Now()))
}

// recordLine is one file line of a record.
type recordLine struct {
	line, path, sha string
	size            int64
}

// recordLines parses a record's body into its root (placedRoot for placed
// files, else the tree's final path) and its file lines; ok is false for
// any malformed line.
func recordLines(body []byte) (string, []recordLine, bool) {
	lines := strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")
	if len(lines) < 4 || !strings.HasPrefix(lines[1], "root\t") {
		return "", nil, false
	}
	rawRoot := strings.TrimPrefix(lines[1], "root\t")
	root := fileid.StripExtendedPathPrefix(rawRoot)
	if rawRoot != placedRoot && !filepath.IsAbs(root) {
		return "", nil, false
	}
	var out []recordLine
	for _, line := range lines[3:] {
		fields := strings.Split(line, "\t")
		if len(fields) < 8 {
			return "", nil, false
		}
		k := len(fields) - 7
		size, err := strconv.ParseInt(fields[k+2], 10, 64)
		if err != nil || size < 0 || !lowerHex64(fields[k+6]) {
			return "", nil, false
		}
		path := strings.Join(fields[:k], "\t")
		if root != placedRoot && (filepath.IsAbs(path) || strings.Contains(path, "..")) {
			return "", nil, false
		}
		out = append(out, recordLine{line: line, path: path, sha: fields[k+6], size: size})
	}
	return root, out, len(out) > 0
}

// metaLine is a file's record line for its metadata m.
func metaLine(path string, m meta, sha string) string {
	return fmt.Sprintf("%s\t%x\t%x\t%d\t%d\t%d\t%d\t%s", path, m.volume, m.id, m.size, m.write, m.change, m.usn, sha)
}

// ctxReader ends a read once ctx is done.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
