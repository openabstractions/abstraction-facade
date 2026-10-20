//! Ruling 3 of RULINGS-2026-11-23-logging-adoption-crash: the first start sets
//! the process-wide logger(), and code that never held the handle logs
//! through it from another module and another thread. The records reach the
//! runtime in the order they were logged. Its own test binary: logger() is
//! the process's.
mod common;
use abstraction_facade_logging::{logger, start_with};
use abstraction_facade_service::Machine;
use common::{copied, Runtime};
use std::time::Duration;

mod deep {
    /// Logs without the handle start returned.
    pub fn work(step: &str) {
        abstraction_facade_logging::logger().expect("logger set by start").info(step, &[("from", "module")]);
    }
}

#[test]
fn logger_is_the_started_handle_for_every_module_and_thread() {
    assert!(logger().is_none(), "logger() before start");
    let runtime = Runtime::new(None);
    let log = start_with(Machine::with_connector("resolver", runtime.clone()), "adopt-logger").expect("start");
    log.info("one", &[]);
    deep::work("two");
    std::thread::spawn(|| logger().expect("logger on another thread").warn("three", &[("from", "thread")]))
        .join()
        .unwrap();
    deep::work("four");
    // A second start leaves the first logger in place.
    let second = start_with(Machine::with_connector("resolver", Runtime::new(None)), "adopt-second").expect("second start");
    logger().unwrap().error("five", &[]);
    drop(second);

    let counts = log.close(Duration::from_secs(5));
    assert_eq!((counts.accepted, counts.written, counts.dropped), (5, 5, 0));
    let messages: Vec<String> = copied(&runtime.writes)
        .iter()
        .map(|frame| {
            let at = frame.find("\"msg\":\"").unwrap() + 7;
            frame[at..at + frame[at..].find('"').unwrap()].to_owned()
        })
        .collect();
    assert_eq!(messages, ["one", "two", "three", "four", "five"]);
    let writes = copied(&runtime.writes);
    assert!(writes[2].contains("\"level\":4") && writes[2].contains("\"from\":\"thread\""), "{}", writes[2]);
    assert!(writes[4].contains("\"level\":8"), "{}", writes[4]);
}
