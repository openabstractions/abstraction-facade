# Rust `log` over OpenAbstractions logging

*For Rust applications that log through the `log` crate's macros.*

Install status: source checkout only, version 0.0.0, not published to crates.io.

`log-over-abstraction-logging` carries the `log` crate's macros into the
OpenAbstractions logging service. Adoption is one line: add this crate to
`Cargo.toml` and call `start`.

<!-- adoption: rust log -->
```rust
fn main() -> Result<(), Box<dyn std::error::Error>> {
    let _log = log_over_abstraction_logging::start("my-app")?;
    log::info!(bytes = 12345; "fetched {}", "index");
    Ok(())
}
```

`start` starts logging as `abstraction_facade_logging::start` does: it
resolves the sink through the installed runtime, installs the crash hook, sets
`logger()` and returns the `Started` handle, which drains the queue when
dropped. It then installs the bridge as `log`'s logger at maximum level Info;
`log::set_max_level` changes the level. `start_with(machine, program)` takes an
explicit machine.

- `error!`, `warn!`, `info!` and `debug!` write at ERROR, WARN, INFO and DEBUG.
  `trace!` writes one step below DEBUG, DEBUG-4.
- Each record carries the attributes `logger` (the record's target, by default
  its module path), `source` (`file:line`), `thread` (the thread's name) and the
  record's key-values as text. A key-value of one of those names replaces the
  bridge's value.
- Records queue at once and reach the service from the writer's thread, with
  the facade's retry, rebind and gap record. `log::logger().flush()` waits up
  to the write timeout for the queue.
- With no runtime, `start` still returns the `Started` handle at once.
  `Started::check` returns the facade's resolution error, and closing reports
  the records that were not delivered.
- When the program already set a `log` logger, `start` still returns the
  `Started` handle and writes one WARN record, `log bridge not installed`.

## Dependencies

The crate depends on `abstraction-facade-logging` and on
[`log`](https://crates.io/crates/log) 0.4, licensed MIT OR Apache-2.0, with
its default features off and `std` and `kv` on. `log` is the only crate from
outside OpenAbstractions in this crate's graph, and no other OpenAbstractions
crate depends on it. `Cargo.lock` pins its version and checksum.

The crate's own tests run with `cargo test --no-default-features`.
