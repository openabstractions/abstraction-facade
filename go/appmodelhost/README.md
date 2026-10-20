# Go App Model binding

`appmodelhost` is the Go binding of the application-local App Model core. It
is generated from the `abi` block of `appmodel.thrift` (idl/LANGUAGE.md DEF-C1)
by `scripts/generate.sh`. Changes go to the definition or to `idl/gen`.

`Open` loads an absolute application-local ABI3 library and creates one core
for an instance. `Registry.Kind`, `Registry.Command` and `Registry.Context`
declare the application's kinds, commands and contexts; a command handler
returns its effects, or its summary in mode propose, and `Refuse` refuses a
call. `Context.Commit`, `Replace` and `Close` record the application's own
steps. `Registry.Serve` carries the core's MCP session over caller-owned stdio
and runs the handlers outside every native call. C++ owns MCP parsing, tools,
revisions, refusal and lifecycle semantics. Undo, jobs and activation are
absent from the Go binding in 0.9.0.

`ServeEmpty` serves a core that declares nothing. `ServeOwned` announces
through the caller-selected native applications@3 owner, uses its
service-issued instance, renews the lease every 10 s and withdraws on exit; its
`declare` argument, when not nil, declares the core's kinds, commands and
contexts before it serves. A refused or lost first reply fails startup. Lease
failure retires the host. `ServeOwned` performs no registration and grants no
OA authority.

The binding runs on Windows amd64. On every other platform, Windows arm64
included, `Open` returns an error until an arm64 test of the binding passes on
arm64 hardware. `panel_review.ps1 -Examples` builds the Windows x64 example
images and their ABI3 DLL, embedding their applications@3 manifests.
