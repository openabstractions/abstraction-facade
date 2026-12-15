//! With no runtime, `start_with` returns at once and installs the bridge;
//! `Started::check` returns the facade's resolution error, and `log::info!`
//! records wait in the queue until close reports them [LOG-S11].
mod support;
use abstraction_facade_logging::logger;
use abstraction_facade_service::{Error, Machine, ResolutionFailure};
use log_over_abstraction_logging::start_with;
use support::{Down, NoRuntime};

#[test]
fn no_runtime_starts_and_check_is_the_resolution_error() {
    let started = start_with(Machine::installed_with_connector(NoRuntime), "log-bridge-test").expect("start never fails");
    assert!(logger().is_some(), "the process logger is set");
    assert_eq!(log::max_level(), log::LevelFilter::Info);
    log::info!("first record");
    let error = started.check(None).expect_err("no runtime");
    match *error.downcast::<Error<Down>>().expect("the facade's error") {
        Error::Resolution(r) => {
            assert_eq!(r.failure, ResolutionFailure::RuntimeUnavailable);
            assert_eq!(r.contract, "abstraction.logging/sink@1");
            assert_eq!(r.cause, Some(Down("no runtime installed")));
        }
        other => panic!("want Error::Resolution, got {other:?}"),
    }
    let counts = started.close(None);
    assert_eq!((counts.failed, counts.written, counts.queued), (1, 0, 0));
}
