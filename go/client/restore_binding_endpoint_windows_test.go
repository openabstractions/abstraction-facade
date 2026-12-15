package client_test

import (
	"fmt"
	"os"
	"sync/atomic"
	"testing"
)

// savedJobsEndpoints numbers this process's restore pipes.
var savedJobsEndpoints atomic.Uint64

// savedJobsEndpoint is a fresh named pipe for this test process.
func savedJobsEndpoint(*testing.T) string {
	return fmt.Sprintf(`\\.\pipe\oa-restore-binding-%d-%d`, os.Getpid(), savedJobsEndpoints.Add(1))
}
