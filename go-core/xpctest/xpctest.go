//go:build oa_xpctest

// Package xpctest runs a package's tests over XPC on macOS.
//
// On macOS a rights-checked connection proves its caller's program over XPC
// alone (ruling 11 of decisions/RULINGS-2026-11-24-backlog-batch.md). An
// AF_UNIX caller there is proven to pid at most. Main runs the test binary
// again as a disposable launchd job that owns every runtime service under one
// isolated name, so the package's listeners and clients meet over XPC with the
// same isolated names `serve runtime --isolated --xpc` derives. Run the tests
// with scripts/gotest.py, which signs the test binary for program proof and
// sets the oa_xpctest tag. Ordinary builds cannot import this package.
package xpctest

import (
	"os"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
)

const (
	nameEnv   = "OA_XPCTEST_NAME"
	outEnv    = "OA_XPCTEST_OUT"
	statusEnv = "OA_XPCTEST_STATUS"
	callerEnv = "OA_XPCTEST_CALLER"
)

// Services lists every runtime service the job owns under its isolated name.
var Services = []string{
	"runtime-v1", "logging-v1", "config-v1", "job-acceptance-v1", "router-v1",
	"model-v1", "storage-content-v1", "asks-application-v1",
	"rights-authorization-v1", "credentials-v1", "inference-v1",
	"inference-remote-v1", "registry-v1", "applications-v1",
	"resource-table-v1", "lend-v1",
}

// Main returns run's exit status. On macOS with cgo it first starts the test
// binary as a launchd job and returns that job's status; run then executes
// inside the job. Where no job can start, Main writes why and runs in place,
// and Endpoint reports that no XPC namespace exists. Setting OA_XPCTEST_NAME
// to empty runs in place over AF_UNIX; Main sets it so after a job fails to start.
func Main(run func() int) int {
	if _, set := os.LookupEnv(nameEnv); set {
		return inJob(run)
	}
	if code, ok := runJob(); ok {
		return code
	}
	// The programs the tests start from this binary inherit the outcome: they
	// run in place at once and write no second reason to their stderr.
	os.Setenv(nameEnv, "")
	return run()
}

// Endpoint names service in this run's isolated XPC namespace. ok is false
// outside a launchd job started by Main.
func Endpoint(service string) (endpoint string, ok bool) {
	name := os.Getenv(nameEnv)
	if name == "" {
		return "", false
	}
	return isolated(name, service)
}

// SecondEndpoint names service in the job's second namespace, for a test that
// runs two hosts of one service side by side, such as an upgrade's
// replacement.
func SecondEndpoint(service string) (endpoint string, ok bool) {
	name := os.Getenv(nameEnv)
	if name == "" {
		return "", false
	}
	return isolated(second(name), service)
}

// Namespaces names the job's two isolated namespaces, as `serve runtime
// --isolated <name> --xpc` takes them, for a test that starts whole runtimes.
// It is empty outside a launchd job started by Main.
func Namespaces() []string {
	name := os.Getenv(nameEnv)
	if name == "" {
		return nil
	}
	return []string{name, second(name)}
}

func second(name string) string { return name + "-b" }

func isolated(name, service string) (string, bool) {
	endpoint, err := bootstrap.IsolatedXPCEndpoint(name, service)
	return endpoint, err == nil
}
