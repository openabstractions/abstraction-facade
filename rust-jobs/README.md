# Rust durable job bindings

*For Rust applications.*

Install status: source checkout only, version 0.0.0, not published to crates.io.

Add the `abstraction-facade-jobs` Cargo package and import `JobMachine` to call [`Machine::resolve_job_acceptance`](https://openabstractions.github.io/reference.html#concept-facade.machine-client), `resolve_job_operations`, `resolve_job_inventory` or `resolve_job_operator`. Each returns the generated client of its contract over the pure base facade's validated [`Binding<C>`](https://openabstractions.github.io/reference.html#concept-facade.service-binding). The package depends only on that core and the generated job API; logging and native IPC are separate optional selections.

```rust
use abstraction_facade_jobs::{wire::RecoverableAcceptance, JobMachine};
use abstraction_facade_native::Scope;
let machine = abstraction_facade_native::discover();
let jobs = machine.resolve_job_acceptance(vec![], Scope::Local).expect("jobs");
let history = jobs.get_history_window().expect("history");
```

The short calls of `abstraction-job-recipes` take a `Machine::resolve_service` binding: `submit`, `reconcile`, `follow`, `cancel` and `copy_result`. Save the full request, key, history epoch, the binding's `reference()`, the logical owner and the required [guarantees](https://openabstractions.org/reference.html#vocabulary) before submission. A transport failure leaves acceptance unknown; reconcile that same identity over the retained binding. `Machine::restore_binding(contract, reference)` binds the saved reference again after a restart without asking the resolver.

`Binding::with_waiting(deadline, cancellation)` supplies a fresh caller budget and keeps the endpoint and reference. Cancelling a wait leaves accepted work running.
