# Rust logging facade

*For Rust applications.*

Install status: source checkout only, version 0.0.0, not published to crates.io.

This optional crate depends on the pure facade core and the generated logging
API. Its default `native` feature adds
[`abstraction-facade-native`](../rust-native/README.md) for `start`; a crate
with its own connector sets `default-features = false` and has no native
dependency. Import `LoggingMachine` for resolved sink and history access:

```rust
use abstraction_facade_logging::{LoggingMachine, logging::{Record, Sink}};
use abstraction_facade_native::Scope;
let machine = abstraction_facade_native::discover();
let log = machine.resolve_logging_sink(vec![], Scope::Local).expect("logging");
log.write(Record { schema: 1, time: "2026-09-13T00:00:00Z".into(),
    msg: "service client".into(), ..Default::default() }).expect("submission");
```

[Sink](https://openabstractions.github.io/reference.html#concept-log.sink) completion confirms local submission. A direct `SinkClient` write never
retries, and its waiting errors preserve uncertain outcomes.

`AsyncWriter` over `ResolvedSink` is the handler an application keeps
(CONTRACT.md `LOG-S12`, `LOG-S13`). `write` and `log` queue and return at once.
The writer retries a failed delivery with backoff, rebinds through the machine,
drops the newest record when its 1024-record queue is full, and delivers a gap
record on recovery. `counts()` reports the loss, and with no callbacks each
transition is one line on standard error:

```rust
use abstraction_facade_logging::{AsyncOptions, AsyncWriter, ResolvedSink};
use abstraction_facade_native::Scope;
let sink = ResolvedSink::resolve(abstraction_facade_native::discover(), vec![], Scope::Local).expect("logging");
let log = AsyncWriter::new(sink, AsyncOptions { program: "app".into(), ..Default::default() });
log.log(0, "service client", Default::default());
```

One-line adoption is generated from logging.thrift into `src/adopt.rs`
(LOG-S17, LOG-S18). `start(program)` returns at once and binds the sink
through the installed runtime on the writer's thread;
`start_with(machine, program)` takes any machine. The returned `Started`
queues records through an `AsyncWriter` and waits for the queue when dropped.
The first start also sets `logger()`, the process's `Started`, for code that
does not hold the handle. The generated panic hook reports a panic with its
backtrace after the queued records and then runs the hook it replaced;
`abstraction.logging/crash@1` resolves after the sink binds or at the first
panic. With no runtime, `start` still succeeds: `Started::check(deadline)`
returns the facade's resolution error, and closing reports the records that
were not delivered.

```rust
let log = abstraction_facade_logging::start("my-app")?;
log.info("worker started", &[("component", "indexer")]);
```

Default bindings receive a fresh budget per call. An explicit absolute deadline
stays fixed; `with_waiting` replaces the waiting policy on the same binding.
History validates bounds, continuation and explicit gap and refusal outcomes.

The crate's own tests run with `cargo test --no-default-features` where no
static `abstraction_ipc` prefix is installed.
