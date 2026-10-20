# Rust durable job bindings

*For Rust applications.*

Install status: source checkout only, version 0.0.0, not published to crates.io.

Add the `abstraction-facade-jobs` Cargo package and import `JobMachine` to call [`Machine::resolve_job_acceptance`](https://openabstractions.github.io/reference.html#concept-facade.machine-client), `resolve_job_operations` or `resolve_job_inventory`. Resolution uses the pure base facade's validated [`Binding<C>`](https://openabstractions.github.io/reference.html#concept-facade.service-binding). The package depends only on that core and the generated job API; logging and native IPC are separate optional selections.

```rust
use abstraction_facade_jobs::{JobMachine, jobs::wire};
use abstraction_facade_native::Scope;
let machine = abstraction_facade_native::discover();
let jobs = machine.resolve_job_acceptance(vec![], Scope::Local).expect("jobs");
let history = jobs.history_window().expect("history");
let submission = wire::Submission { kind: "download".into(), ..Default::default() };
let accepted = jobs.submit(submission);
```

Jobs expose `history_window`, `submit`, `reconcile`, `observe`, `cancel_work`, `read_result` and `copy_result`. Save the full request, key, history epoch, endpoint, owner and required [guarantees](https://openabstractions.org/reference.html#vocabulary) before submission. A transport failure leaves acceptance unknown; reconcile that same identity over the retained binding. `Jobs::restore(connector, endpoint, owner, required, deadline, cancellation)` restores the client from caller-retained data without discovery.

Default bindings provide a fresh five-second budget per call; `copy_result` shares one budget across its chunks. An explicit absolute deadline and cancellation signal stay fixed. `with_waiting(deadline, cancellation)` supplies a fresh caller budget and keeps the endpoint and owner. Cancelling a wait leaves accepted work running. The Inventory binding has the same waiting accessor. `Jobs::new` accepts a caller-supplied generated transport, whose waiting policy that caller controls.

`copy_result` streams one 64 KiB chunk at a time, pins the operation ID and total for that copy, handles partial writes and returns the confirmed bytes. `CopyError` carries the confirmed count and the typed original cause; a non-data result is `Error::Outcome`, with no retry or polling. A caller of `read_result` keeps the total and operation while it assembles chunks itself.

Inventory returns at most 64 snapshots per page, with an opaque continuation and an explicit gap.
