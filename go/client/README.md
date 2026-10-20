# Go facade client

*For Go applications.*

Install status: published; 0.3.0 shipped `go/v0.6.1`, and `go get github.com/openabstractions/abstraction-facade/go@v0.6.1` fetches it.

Package `client` binds an application to capability services through the
installed runtime. `Discover` authenticates the runtime from installation
evidence; `NewVerified` takes an explicit endpoint and server expectation.
`ResolveJobs` and `ResolveJobOperations` return a `JobsClient` for recoverable
job acceptance, observation and result reads.

## Naming the provider that served you

`ResolveService` binds one exact versioned contract identity and returns a
[`Binding`](https://openabstractions.github.io/reference.html#concept-facade.service-binding). `Binding.Reference()` names the provider that answered, read-only, so
an application can say which provider served it (CONTRACT.md `FAC-B4`). It is the
resolver's [`ServiceReference`](https://openabstractions.github.io/reference.html#concept-facade.service-reference): `Provider`, `Capability`, `Contract`,
`Guarantees` (a guarantee is a contract-specific promise; see the
[reference vocabulary](https://openabstractions.org/reference.html#vocabulary)), `Scope`, `Transport` and `Endpoint`. Each call returns an
independent copy, and the reference grants nothing.

```go
binding, err := client.Discover().ResolveService(ctx, "abstraction.storage/content-reader@1", client.Requirements{})
if err != nil {
	return err
}
log.Printf("reused from %s", binding.Reference().Provider)
reader := storage.NewWithTransport(binding.Transport())
```

## Who owns a job

The runtime files every accepted submission under a caller scope built from two
facts it observes on the connection:

- the authenticated account: the Windows SID or the POSIX UID;
- the absolute path of the calling program's executable, as the operating system
  reports it for the running process.

Caller scope is this job-filing identity. `Requirements.Scope` names placement
(`local`, `remote` or `any`), a separate field on a separate type. Request
fields, process IDs and code signatures play no part. Identity keys,
receipts, observation and result bytes are visible only inside the scope that
submitted them. `runtime.OwnerProgramScope` defines the scope value.

| Event | Scope | Earlier work |
| --- | --- | --- |
| The program restarts, or the machine reboots | Same | A new process reconciles, observes and reads it |
| The runtime is upgraded or reinstalled | Same | Accepted work continues under the same receipts |
| The program is reinstalled at the same path | Same | A process started after the reinstall reaches it |
| Another executable in the same account calls | Different | Unreachable from that executable |
| The program is moved, or reinstalled at a different path | Different | Unreachable from the new path; reachable from the old path |
| Another account calls | Different | Unreachable |

Reconciling an identity the caller's scope has never accepted returns
`definitely_not_accepted` and seals that identity in the caller's scope. A moved
program that reconciles its old identities seals them at the new path. The
receipts at the old path are unchanged, and the work they name keeps running.

On Linux the path comes from `/proc/<pid>/exe` with symlinks resolved: a launcher
symlink into a versioned directory scopes the versioned target. A process whose
executable was replaced or deleted while it ran cannot prove its path and is
refused until it restarts. An interpreted application is scoped by its
interpreter executable, and every application of one account on that interpreter
shares a scope.

## Keeping continuity across reinstall

1. Install the executable at one absolute path per account and reinstall to that
   path. Keep version numbers out of it, including out of symlink targets.
2. Before `Submit`, persist the request identity (key and history epoch), the
   complete submission and `JobsClient.Binding()`. Store them outside the
   installation directory, where reinstall leaves them.
3. After a restart or reinstall, restore the binding and continue with the saved
   identity. `RestoreJobs` authenticates the saved endpoint through the machine's
   trust, refuses a different logical owner and never resubmits. This is Go's
   form of resuming work after restart; in C++ it is client reconstruction, in
   Python it is `Jobs.restore_installed()` / `Jobs.restore()`, and in Rust it
   is `Jobs::restore()`.

```go
jobs, err := client.Discover().RestoreJobs(ctx, saved.Binding)
if err != nil {
	return err
}
result, err := jobs.Reconcile(ctx, saved.Identity)
// accepted: ObserveWork and CopyResult with saved.Identity
```

`saved` is the application's own persisted record. A reinstall that must change
the executable path gives up the unfinished work of the old path: read results
before moving, or run the old executable once more to collect them. The runtime
has no transfer between program scopes. `acceptanceprovider.MigrateLegacy` is an
operator tool for unowned legacy job directories and assigns no work between
program scopes.
