# Resolved credentials holder and applier

*For Rust applications.*

Install status: source checkout only, version 0.0.0, not published to crates.io.

This optional crate adds `CredentialsMachine` to the pure facade [`Machine<C>`](https://openabstractions.github.io/reference.html#concept-facade.machine-client).
`resolve_credentials_holder(vec![], abstraction_facade_native::Scope::Local)` returns the generated `wire::HolderClient<Binding<C>>` for
`abstraction.credentials/holder@1`; `resolve_credentials_applier(vec![], abstraction_facade_native::Scope::Local)`
returns the generated `wire::ApplierClient<Binding<C>>` for [`abstraction.credentials/applier@1`](https://openabstractions.github.io/reference.html#concept-credentials.applier-service).
Select installed native IPC through the separate facade-native crate.

`Holder::store`, `rotate`, `revoke`, `list` and `audit` are each a rights
decision on the bound caller, and no reply carries secret bytes. The applier
serves only programs the receiving host designated as enforcers; every other
caller reads `forbidden`. The service validates every input, and no call is retried.

```rust
use abstraction_facade_credentials::{CredentialsMachine, wire::{self, Holder as _}};
use abstraction_facade_native::Scope;
let machine = abstraction_facade_native::discover();
let credentials = machine.resolve_credentials_holder(vec![], Scope::Local).expect("credentials");
let result = credentials.store(String::new(), wire::Registration {
    name: "openrouter".into(), kind: "header".into(), header: "Authorization".into(),
    secret: b"...".to_vec(), ..Default::default()
});
```

The crate depends only on the facade core and the generated credentials
protocol, which depends on the pure shared frame contract.
