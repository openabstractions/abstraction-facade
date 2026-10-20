# Resolved questions and question operator

*For Rust applications.*

Install status: source checkout only, version 0.0.0, not published to crates.io.

This optional crate adds `AsksMachine` to the pure facade [`Machine<C>`](https://openabstractions.github.io/reference.html#concept-facade.machine-client).
`resolve_asks_application(vec![], abstraction_facade_native::Scope::Local)` returns the generated
`wire::QuestionApplicationClient<Binding<C>>` for `abstraction.asks/application@1`;
`resolve_asks_operator(vec![], abstraction_facade_native::Scope::Local)` returns
`wire::QuestionOperatorClient<Binding<C>>` for `abstraction.asks/operator@1`. Select installed native
IPC through the separate facade-native crate.

`QuestionApplication::ask` and `observe` admit and observe questions in the caller's bound
scope. `gone` reports a retired or forgotten question and is neither approval
nor refusal. `QuestionOperator::list_questions`, `answer_question` and
`retire_question` are each subject to the
host's operator policy; `forbidden` and `unavailable` carry no records. Retiring
returns the question's record on the retiring call and none when replayed.
The service validates every input. No call is retried automatically.

```rust
use abstraction_facade_asks::{AsksMachine, wire::{self, QuestionApplication as _}};
use abstraction_facade_native::Scope;
let machine = abstraction_facade_native::discover();
let questions = machine.resolve_asks_application(vec![], Scope::Local).expect("asks");
let observation = questions.ask(wire::ApplicationQuestion {
    request_key: "req-1".into(), key: "confirm-delete".into(), ..Default::default()
}).expect("ask");
```

The crate depends only on the facade core and the generated asks protocol, which
depends on the pure shared frame contract.
