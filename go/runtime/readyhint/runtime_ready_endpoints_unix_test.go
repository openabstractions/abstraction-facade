//go:build unix

package readyhint

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openabstractions/abstraction-storage/go/layout"
)

func endpointForTest(t *testing.T, name string) string {
	return filepath.Join(t.TempDir(), name, "runtime-v1.sock")
}

// readyRootForTest points XDG_RUNTIME_DIR at a test folder private to this
// account, as the platform makes that folder, and answers the
// runtime root layout reads from it; readyChannelForTest names an
// endpoint's channel through runtimeReadyChannelOf.
func readyRootForTest(t *testing.T) string {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	root, err := layout.RuntimeEndpointRoot()
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func readyChannelForTest(t *testing.T, root, endpoint string) runtimeReadyChannel {
	c, err := runtimeReadyChannelOf(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if c != runtimeReadyChannelIn(root, endpoint) {
		t.Fatalf("the channel of %q does not lie under the runtime root %q: %+v", endpoint, root, c)
	}
	return c
}
