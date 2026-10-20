# abstraction-facade/go

*For Go applications.*

Module path `github.com/openabstractions/abstraction-facade/go`. The public
package is [`client/`](client/README.md); `Discover()` there resolves the
installed runtime into capability clients.

[`oatest/`](oatest/oatest.go) starts a real runtime in process for an
application's own tests: the runtime host with its registry, a router, an
inference provider, an applications service and a job executor, on endpoints
private to the test. Call `oatest.Main` from `TestMain` so the runtime writes
temporary per-user folders.
