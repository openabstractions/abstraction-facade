package programfiles

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	cas "github.com/openabstractions/abstraction-cas/go"
)

// InstallRecordFile is the install record an OpenAbstractions package writes
// in its own folder under the account's install root.
const InstallRecordFile = "connect.json"

// installRecordLimit bounds the bytes read from an install record.
const installRecordLimit = 64 << 10

// InstallRecord is connect.json format 3 in an account's package folder:
// Program is the program the package registers, and Install is new on every
// fresh install and kept by repair and update. The runtime ignores Version.
type InstallRecord struct {
	Format  int    `json:"format"`
	Program string `json:"program"`
	Install string `json:"install"`
	Version string `json:"version,omitempty"`
}

// ReadInstallRecord reads folder's install record. found reports that a
// record file exists; a record that is not format 3 reads as zero.
func ReadInstallRecord(folder string) (record InstallRecord, found bool) {
	f, err := os.Open(filepath.Join(folder, InstallRecordFile))
	if err != nil {
		return InstallRecord{}, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, installRecordLimit))
	if err != nil || json.Unmarshal(raw, &record) != nil || record.Format != 3 {
		return InstallRecord{}, true
	}
	return record, true
}

// EncodeInstallRecord is r's file content, format 3.
func EncodeInstallRecord(r InstallRecord) ([]byte, error) {
	r.Format = 3
	if r.Program == "" || r.Install == "" {
		return nil, errors.New("programfiles: an install record names its program and install")
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// WriteInstallRecord replaces folder's install record with r in one rename.
func WriteInstallRecord(folder string, r InstallRecord) error {
	raw, err := EncodeInstallRecord(r)
	if err != nil {
		return err
	}
	return cas.ReplaceLimit(filepath.Join(folder, InstallRecordFile), installRecordLimit, raw)
}

// NewInstallID is a fresh install identifier.
func NewInstallID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
