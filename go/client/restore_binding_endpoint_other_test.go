//go:build !windows

package client_test

import (
	"path/filepath"
	"testing"

	"github.com/openabstractions/abstraction-identity/go/privatedir/privatetest"
)

// savedJobsEndpoint is a socket in the test's private folder.
func savedJobsEndpoint(t *testing.T) string {
	return filepath.Join(privatetest.Dir(t), "jobs")
}
