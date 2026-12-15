# Rust service client core

*For Rust applications and capability-crate authors.*

Install status: source checkout only, version 0.0.0, not published to crates.io.

`abstraction-facade-service` provides transport-independent [`Machine<C>`](https://openabstractions.github.io/reference.html#concept-facade.machine-client), validated
resolution and [`Binding<C>`](https://openabstractions.github.io/reference.html#concept-facade.service-binding). Its only package dependency is the pure shared
`abstraction-frame` trait at `../../abstraction-identity/rust-frame`. Generated
resolver types remain in `../rs`.

Supply a `Connector` with `Machine::with_connector(endpoint, connector)`. The
connector implements the shared frame trait and enforces peer identity, supported
scope/transport, bounded frames, cancellation and the supplied absolute deadline.
Resolution validates the contract, provider,
[guarantees](https://openabstractions.org/reference.html#vocabulary) and scope
before invoking the selected endpoint. An alternate connector needs no native
IPC link.

`Binding::reference()` names the provider that answered, read-only, so an
application can say which provider served it (CONTRACT.md `FAC-B4`). It borrows
the resolver's [`wire::ServiceReference`](https://openabstractions.github.io/reference.html#concept-facade.service-reference): `provider`, `capability`, `contract`,
`guarantees`, `scope`, `transport` and `endpoint`. It grants nothing, and a
binding from `Binding::restore` reads `None`.

```rust
use abstraction_facade_service::wire;

let machine = abstraction_facade_native::discover();
let binding = machine.resolve_service("abstraction.storage/content-reader@1", vec![], wire::Scope::Local)?;
println!("reused from {}", binding.reference().unwrap().provider);
```

A resolved `Binding` retains the selected endpoint. An explicit absolute deadline
spans resolution and calls. Defaults provide five seconds per call. Shared
`ScopedTransport::call_scope` freezes one budget for a composite operation such
as a multi-chunk copy. `with_waiting` supplies a waiting policy on the same
binding; `with_limit` retains that policy and cancellation.
`with_call_deadline(limit)` bounds one call by the earlier of that limit and
the retained deadline. `Binding::restore` uses a caller-retained endpoint and
supplied connector without discovery.

Optional packages are independently selected:

- `../rust-native`: installed shared IPC connector and native bootstrap.
- `../rust-logging`: generated logging sink plus validated history helpers.
- `../rust-log-over-abstraction-logging`: the `log` crate's macros over logging.
- `../rust-jobs`: acceptance, operation and inventory semantics.

Keep the sibling source paths declared by Cargo.toml and run
`cargo test --offline --manifest-path Cargo.toml`. Pure core and jobs tests require
no native library or logging package. Native consumers separately install the
identity C++ static library and set `OA_IPC_PREFIX` to its absolute prefix.
`OA_IPC_CHECK_ONLY=1 cargo check` type-checks native consumers without it.
