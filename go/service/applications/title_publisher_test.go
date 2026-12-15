package applications

import (
	"os"
	"path/filepath"
	"testing"
)

// A program's signer is verified once per file stamp.
func TestPublisherVerifiedOncePerStamp(t *testing.T) {
	program := filepath.Join(t.TempDir(), "app.exe")
	if err := os.WriteFile(program, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	c := &PublisherCache{Verify: func(string) string { calls++; return "signer" }}
	if c.Held(program) != "" {
		t.Fatal("an unverified program has a held signer")
	}
	c.Refresh(program)
	if c.Refresh(program) != "signer" || c.Held(program) != "signer" || calls != 1 {
		t.Fatalf("verified %d times for one stamp", calls)
	}
	if err := os.WriteFile(program, []byte("two"+"longer"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.Refresh(program)
	if calls != 2 {
		t.Fatal("a changed file kept its old verdict")
	}
}

// A program rewritten at the same size with its old modification time put
// back is verified again, and its old signer is no longer held.
func TestPublisherOfARewrittenProgramIsVerifiedAgain(t *testing.T) {
	program := filepath.Join(t.TempDir(), "app.exe")
	if err := os.WriteFile(program, []byte("signed build"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(program)
	if err != nil {
		t.Fatal(err)
	}
	signer := "platform:Microsoft"
	c := &PublisherCache{Verify: func(string) string { return signer }}
	if c.Refresh(program) != signer {
		t.Fatal("the first display read no signer")
	}
	if err := os.WriteFile(program, []byte("others build"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(program, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	signer = ""
	if held := c.Held(program); held != "" {
		t.Fatalf("the rewritten program holds the old signer %q", held)
	}
	if got := c.Refresh(program); got != "" {
		t.Fatalf("the rewritten program reads the old signer %q", got)
	}
}

// On a volume without content stamps a program has no signer: the verdict is
// read by name and cannot be tied to the bytes there now.
func TestAProgramWithoutAStampHasNoSigner(t *testing.T) {
	program := filepath.Join(t.TempDir(), "app.exe")
	if err := os.WriteFile(program, []byte("signed build"), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := contentStamp
	contentStamp = func(string) (string, bool) { return "", false }
	t.Cleanup(func() { contentStamp = saved })
	c := &PublisherCache{Verify: func(string) string { return "platform:Microsoft" }}
	if got := c.Refresh(program); got != "" {
		t.Fatalf("an unstamped program reads the signer %q", got)
	}
	if got := c.Held(program); got != "" {
		t.Fatalf("an unstamped program holds the signer %q", got)
	}
}
