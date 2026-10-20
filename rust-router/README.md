# abstraction-facade-router

*For Rust applications.*

Install status: source checkout only, version 0.0.0, not published to crates.io.

Resolves `abstraction.router/router@1` through a facade [`Machine`](https://openabstractions.github.io/reference.html#concept-facade.machine-client) and returns the
generated `wire::RouterClient<Binding<C>>`. `models` and `hosts` read inventory;
`pick` chooses a permitted host. The router's policy decides every call. A
refused call is a `wire::CallError::Service` whose code is `forbidden` for an
evaluated denial and `policy_unavailable` when the decision could not be obtained.

```rust
use abstraction_facade_router::{RouterMachine, wire::{self, Router as _}};
use abstraction_facade_native::Scope;
let machine = abstraction_facade_native::discover();
let router = machine.resolve_router(vec![], Scope::Local).expect("router");
let hosts = router.hosts(false).expect("hosts");
let picked = router.pick(wire::PickRequest { model: "local/chat".into(), ..Default::default() });
```

The crate depends on the pure resolver core and the generated
`abstraction-router-api` crate. Select `rust-native` separately for native
transport.
