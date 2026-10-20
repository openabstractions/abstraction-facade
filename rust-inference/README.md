# Resolved model calls

*For Rust applications.*

Install status: source checkout only, version 0.0.0, not published to crates.io.

This optional crate adds `InferenceMachine` to the pure facade [`Machine<C>`](https://openabstractions.github.io/reference.html#concept-facade.machine-client).
`resolve_inference_chat(vec![], abstraction_facade_native::Scope::Local)` returns the generated
`wire::ChatClient<Binding<C>>` for `abstraction.inference/chat@1`. Select installed native IPC through the separate
facade-native crate.

`Chat::start` admits a request and returns its operation. `Chat::observe` reads
pages of deltas from a cursor until the end delta, which carries the reply's
outcome, usage, host and model; the part deltas before it carry the text.
`Chat::cancel` stops an operation the caller started. A start refusal is an
admission carrying that outcome. Each call gets the binding's call budget; a
caller that observes with a longer wait sets a deadline with `with_waiting` on
the binding first. Start is never retried.

```rust
use abstraction_facade_inference::{InferenceMachine, wire::{self, Chat as _}};
use abstraction_facade_native::Scope;
let machine = abstraction_facade_native::discover();
let chat = machine.resolve_inference_chat(vec![], Scope::Local).expect("inference");
let admission = chat.start(wire::Request { model: "local/chat".into(), ..Default::default() }).expect("start");
let page = chat.observe(admission.operation, 0, 256, 65536, 1000).expect("observe");
```

The crate depends only on the facade core and the generated inference protocol.
