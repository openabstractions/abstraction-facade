//! Acceptance 4 of the ruling 2026-11-24 rust log bridge: with no runtime,
//! `start_with` returns the facade's resolution error and installs nothing,
//! and `log::info!` afterwards reaches no sink.
mod support;
use abstraction_facade_logging::logger;
use abstraction_facade_service::{Error, Machine, ResolutionFailure};
use log_over_abstraction_logging::start_with;
use support::{Down, NoRuntime};

#[test]
fn no_runtime_is_the_resolution_error_and_installs_nothing() {
    let error = match start_with(Machine::installed_with_connector(NoRuntime), "log-bridge-test") {
        Ok(_) => panic!("start produced a logger with no runtime"),
        Err(error) => error,
    };
    match *error {
        Error::Resolution(r) => {
            assert_eq!(r.failure, ResolutionFailure::RuntimeUnavailable);
            assert_eq!(r.contract, "abstraction.logging/sink@1");
            assert_eq!(r.cause, Some(Down("no runtime installed")));
        }
        other => panic!("want Error::Resolution, got {other:?}"),
    }
    assert!(logger().is_none(), "no process logger");
    assert_eq!(log::max_level(), log::LevelFilter::Off, "log keeps its no-op logger");
    log::set_max_level(log::LevelFilter::Info);
    log::info!("to no ring");
    // log's logger is still its no-op one: setting ours now succeeds.
    struct Probe;
    impl log::Log for Probe {
        fn enabled(&self, _: &log::Metadata<'_>) -> bool {
            false
        }
        fn log(&self, _: &log::Record<'_>) {}
        fn flush(&self) {}
    }
    static PROBE: Probe = Probe;
    assert!(log::set_logger(&PROBE).is_ok(), "start installed a logger with no runtime");
}
