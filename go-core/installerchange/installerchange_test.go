package installerchange

import (
	"errors"
	"os"
	"testing"
)

// A test program reads itself as under test, marks the programs it starts,
// records a change it asks for without a stand-in and refuses it, and hands
// a change to the stand-in it set.
func TestATestProgramChangesNoInstalledPackage(t *testing.T) {
	if !UnderTest() || os.Getenv(underTestMark) == "" {
		t.Fatalf("under test %v, mark %q", UnderTest(), os.Getenv(underTestMark))
	}
	before := len(Recorded())
	change := Change{Kind: "remove", Package: "{00000000-0000-0000-0000-000000000000}", Arguments: []string{"/x"}}
	if real, err := Admit(change); real || !errors.Is(err, ErrUnderTest) {
		t.Fatalf("a change without a stand-in: real %v, %v", real, err)
	}
	if got := Recorded(); len(got) != before+1 || got[before].Package != change.Package {
		t.Fatalf("recorded %+v", got)
	}
	var handed []Change
	restore := StandIn(func(c Change) error { handed = append(handed, c); return nil })
	real, err := Admit(change)
	restore()
	if real || err != nil || len(handed) != 1 || handed[0].Kind != "remove" {
		t.Fatalf("with a stand-in: real %v, %v, handed %+v", real, err, handed)
	}
	if len(Recorded()) != before+1 {
		t.Fatal("a change the stand-in took was recorded as refused")
	}
}
