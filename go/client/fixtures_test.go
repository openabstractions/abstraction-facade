package client

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-identity/listen"
)

// endpointSeq numbers fixture endpoints within this process.
var endpointSeq atomic.Int64

// unusedEndpoint is an endpoint path nobody listens on.
func unusedEndpoint(t *testing.T, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\oa-%s-%d-%d`, name, os.Getpid(), endpointSeq.Add(1))
	}
	dir, err := os.MkdirTemp("", "oa-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, name+".sock")
}

// countedResolverConn counts the bytes a fixture server reads.
type countedResolverConn struct {
	listen.Conn
	count *atomic.Int64
}

func (c countedResolverConn) SetDeadline(at time.Time) error {
	return c.Conn.(interface{ SetDeadline(time.Time) error }).SetDeadline(at)
}

func (c countedResolverConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.count.Add(int64(n))
	return n, err
}
