package readyhint

import (
	"path/filepath"
	"testing"
)

func endpointForTest(t *testing.T, name string) string {
	return `\\.\pipe\openabstractions-readyhint-test-` + name + `-runtime`
}

// readyRootForTest is a fixture runtime root, and readyChannelForTest names
// an endpoint's channel under it.
func readyRootForTest(t *testing.T) string {
	return filepath.Join(t.TempDir(), "openabstractions")
}

func readyChannelForTest(t *testing.T, root, endpoint string) runtimeReadyChannel {
	return runtimeReadyChannelIn(root, endpoint)
}
