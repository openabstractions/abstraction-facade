//! Acceptance 1 of the ruling 2026-11-24 rust log bridge: `log`'s levels and
//! attributes through the generated `start_with` over the scripted runtime,
//! read back from the sink's frames with the generated Record codec.
mod support;
use abstraction_facade_service::Machine;
use log_over_abstraction_logging::start_with;
use std::time::Duration;
use support::{records, Runtime};

/// A Display that writes some text and then fails.
struct Fails;
impl std::fmt::Display for Fails {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("partial")?;
        Err(std::fmt::Error)
    }
}

#[test]
fn levels_and_attributes_reach_the_sink() {
    let runtime = Runtime::new(None);
    let started = start_with(Machine::with_connector("resolver", runtime.clone()), "log-bridge-test").expect("start");
    assert_eq!(log::max_level(), log::LevelFilter::Info);
    log::debug!("below the default level");

    log::set_max_level(log::LevelFilter::Trace);
    log::error!("at error");
    log::warn!("at warn");
    log::info!("at info");
    log::debug!("at debug");
    log::trace!("at trace");
    let line = line!() + 4;
    std::thread::Builder::new()
        .name("fetch".into())
        .spawn(|| {
            log::info!(target: "app::net", bytes = 12345; "fetched {}", "x");
        })
        .unwrap()
        .join()
        .unwrap();
    log::info!(logger = "replaced", thread = "named"; "key-values replace");
    // A failing Display keeps its text so far, and the record is queued.
    log::info!("{}", Fails);
    // The writer's own threads queue nothing.
    std::thread::Builder::new()
        .name("abstraction.logging test".into())
        .spawn(|| log::info!("from a writer thread"))
        .unwrap()
        .join()
        .unwrap();
    log::logger().flush();
    let counts = started.close(Duration::from_secs(10));
    assert_eq!((counts.written, counts.dropped, counts.failed), (8, 0, 0));

    let got = records(&runtime);
    let levels: Vec<(i64, &str)> = got.iter().map(|r| (r.level, r.msg.as_str())).collect();
    assert_eq!(
        levels,
        vec![
            (8, "at error"),
            (4, "at warn"),
            (0, "at info"),
            (-4, "at debug"),
            (-8, "at trace"),
            (0, "fetched x"),
            (0, "key-values replace"),
            (0, "partial"),
        ]
    );
    assert_eq!(got[0].attrs["logger"], module_path!());
    let fetched = &got[5].attrs;
    assert_eq!(fetched["logger"], "app::net");
    assert_eq!(fetched["thread"], "fetch");
    assert_eq!(fetched["bytes"], "12345");
    let source = &fetched["source"];
    assert_eq!(*source, format!("{}:{line}", file!()));
    assert!(source.contains("levels.rs"), "{source}");
    assert_eq!(fetched.len(), 4, "{fetched:?}");
    assert_eq!((got[6].attrs["logger"].as_str(), got[6].attrs["thread"].as_str()), ("replaced", "named"));
    assert!(got.iter().all(|r| r.identity.len() == 1 && r.identity[0].program == "log-bridge-test"));
}
