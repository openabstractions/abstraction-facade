# Resolved model calls

*For Rust applications.*

Install status: source checkout only, version 0.0.0, not published to crates.io.

This optional crate adds `InferenceMachine` to the pure facade [`Machine<C>`](https://openabstractions.github.io/reference.html#concept-facade.machine-client).
`resolve_inference(vec![], abstraction_facade_native::Scope::Local)` returns `Chat<C>` for
`abstraction.inference/chat@1`. Select installed native IPC through the separate
facade-native crate.

`Chat::complete` starts a request, observes it to its end and folds the deltas
into the reply. `Chat::stream` returns an `Iterator` of
`Result<Delta, Error>`; dropping it before the end delta cancels the operation.
A start refusal is a reply, or one end delta, carrying that outcome. Each
observe gets a fresh budget of five seconds plus its wait, bounded by any
retained caller deadline. Start, observe and cancel preserve caller cancellation.
Pages are checked
against their outcome shapes, and start is never retried.

```rust
use abstraction_facade_inference::{InferenceMachine, wire};
use abstraction_facade_native::Scope;
let machine = abstraction_facade_native::discover();
let chat = machine.resolve_inference(vec![], Scope::Local).expect("inference");
let reply = chat.complete(wire::Request { model: "local/chat".into(), ..Default::default() });
```

The crate depends only on the facade core and the generated inference protocol.
