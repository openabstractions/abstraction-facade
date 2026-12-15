# Pure Go facade core

*For maintainers of the Go facade.*

Module `github.com/openabstractions/abstraction-facade/go-core` holds the
generated facade protocol types and the resolution and bootstrap packages that
[`go/client`](../go/client/README.md) builds on. Applications import
`go/client`.

A program that binds a single service, such as a service's own adoption
package, binds through `resolution`: `resolution.Discover()` returns a `Machine`,
and a package that accepts any binder takes a `resolution.ServiceResolver`.

Install: `go get github.com/openabstractions/abstraction-facade/go-core@v0.8.0`.

The `protected` package carries a protected operation between the runtime,
the operator presenter and the elevated helper: the runtime's ticket broker,
the helper's exchange and the Windows launch through the administrator prompt
([CONTRACT.md](../CONTRACT.md) FAC-H1..FAC-H4).

The `powershell` package (`Literal`, `EncodedCommand`, `UTF8Stdin`) owns
PowerShell quoting. The `redact` package removes secrets from text before it
reaches logs or errors.

A test binary that deliberately reaches an installed runtime sets
`OA_TEST_ALLOW_INSTALLED_RUNTIME=1`.
