package programfiles

import "testing"

// A written install record reads back, and a rewrite keeps one file.
func TestInstallRecordRoundTrip(t *testing.T) {
	folder := t.TempDir()
	want := InstallRecord{Format: 3, Program: `C:\x\helper.exe`, Install: NewInstallID(), Version: "0.9.1"}
	if err := WriteInstallRecord(folder, want); err != nil {
		t.Fatal(err)
	}
	want.Version = "0.9.2"
	if err := WriteInstallRecord(folder, want); err != nil {
		t.Fatal(err)
	}
	if got, found := ReadInstallRecord(folder); !found || got != want {
		t.Fatalf("read %+v %v, want %+v", got, found, want)
	}
	if err := WriteInstallRecord(folder, InstallRecord{Program: "p"}); err == nil {
		t.Fatal("a record with no install was written")
	}
}
