# Resolved configuration editor

*For Rust applications.*

Install status: source checkout only, version 0.0.0, not published to crates.io.

This optional crate adds `ConfigMachine` to the pure facade [`Machine<C>`](https://openabstractions.github.io/reference.html#concept-facade.machine-client).
`resolve_config_editor(vec![], abstraction_facade_native::Scope::Local)` returns the generated `wire::ConfigEditorClient<Binding<C>>`
bound to `abstraction.config/editor@1`. Select installed native IPC through the
separate facade-native crate, or supply another trusted Connector.

`read_user` returns the service user's rung and its revision. `replace_user`
compares the expected revision and returns the generated outcome: `applied` or
`conflict` with a snapshot, `forbidden` for an evaluated edit-policy refusal, or
`unavailable` when the policy decision could not be obtained. Both refusals carry
empty values and an empty revision and change nothing; `unavailable` may be
retried. The service refuses an empty expected revision. There is no
automatic retry; reread to reconcile an uncertain replacement.

```rust
use abstraction_facade_config::{ConfigMachine, wire::{self, ConfigEditor as _}};
use abstraction_facade_native::Scope;
let machine = abstraction_facade_native::discover();
let editor = machine.resolve_config_editor(vec![], Scope::Local).expect("config editor");
let snapshot = editor.read_user().expect("read");
let mut values = wire::UserSettings::default();
values.off.insert("example".into(), "disabled".into());
let result = editor.replace_user(snapshot.revision, values).expect("replace");
```

The crate depends only on the facade core and the generated config protocol,
which depends on the pure shared frame contract.
