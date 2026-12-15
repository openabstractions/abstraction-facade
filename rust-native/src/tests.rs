use super::*;

#[cfg(target_os = "linux")]
#[test]
fn ordinary_and_resolver_connections_keep_their_raw_routes() {
    use std::{
        io::{Read, Write},
        os::unix::net::UnixListener,
        thread,
        time::{SystemTime, UNIX_EPOCH},
    };

    const SESSION: u32 = abstraction_ipc::framing::SESSION_FLAG as u32;
    const CHANNEL_OPEN: u32 = abstraction_ipc::framing::CHANNEL_OPEN as u32;
    const ONE_EXCHANGE: u32 = abstraction_ipc::framing::HELLO_SINGLE as u32;
    const REQUEST: &[u8] = b"\0raw\xff";
    const REPLY: &[u8] = b"ack";
    let path = std::env::temp_dir().join(format!(
        "oa-raw-route-{}-{}",
        std::process::id(),
        SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_nanos()
    ));
    let listener = UnixListener::bind(&path).unwrap();
    // The calls carry no limit (IPC-D1): each ends at the fixture's reply.
    let worker = thread::spawn(move || {
        for _ in 0..2 {
            let (mut peer, _) = listener.accept().expect("raw fixture accept");
            let mut header = [0; 4];
            peer.read_exact(&mut header).unwrap();
            // The native library opens a channel first (IPC-S7); this
            // fixture serves one exchange per connection.
            let mut word = u32::from_be_bytes(header);
            if word == CHANNEL_OPEN {
                peer.write_all(&ONE_EXCHANGE.to_be_bytes()).unwrap();
                peer.read_exact(&mut header).unwrap();
                word = u32::from_be_bytes(header);
            }
            let expected_session = word & SESSION;
            assert_eq!(word, expected_session | REQUEST.len() as u32);
            if expected_session == SESSION {
                peer.write_all(&SESSION.to_be_bytes()).unwrap();
            }
            let mut request = [0; REQUEST.len()];
            peer.read_exact(&mut request).unwrap();
            assert_eq!(&request[..], REQUEST);
            peer.write_all(&(REPLY.len() as u32).to_be_bytes()).unwrap();
            peer.write_all(REPLY).unwrap();
        }
    });
    let endpoint = path.to_str().unwrap();
    let connector = NativeConnector::default();
    let ordinary = connector.connect(endpoint, None, None, 512)
        .and_then(|transport| transport.exchange_frame(REQUEST));
    let resolver = connector.connect_resolver(endpoint, None, None, 512)
        .and_then(|transport| transport.exchange_frame(REQUEST));
    let observed = worker.join();
    std::fs::remove_file(&path).unwrap();
    observed.unwrap();
    assert_eq!(ordinary.unwrap(), REPLY);
    assert_eq!(resolver.unwrap(), REPLY);
}

#[cfg(target_os = "linux")]
#[test]
fn generated_facade_describe_negotiates_only_with_timed_abi() {
    use abstraction_facade_service::wire::{Endpoint, EndpointClient, FrameTransport};
    use abstraction_facade_service::{Binding, Error, DEFAULT_MAX_FRAME};
    use std::{
        cell::RefCell,
        io::{Read, Write},
        os::unix::net::{UnixListener, UnixStream},
        path::Path,
        thread,
        time::{SystemTime, UNIX_EPOCH},
    };

    const REPLY: &[u8] = br#"{"version":1,"service":"abstraction.facade/endpoint@1","method":"Describe","ok":true,"payload":{"value":{"outcome":"described","program":"fixture","version":"1","services":[]}}}"#;
    const SESSION: u32 = abstraction_ipc::framing::SESSION_FLAG as u32;
    const HELLO: u32 = abstraction_ipc::framing::SESSION_HELLO as u32;
    const ACCEPT: u32 = abstraction_ipc::framing::HELLO_ACCEPT as u32;
    const LENGTH: u32 = abstraction_ipc::framing::LENGTH_MASK as u32;
    // The caller's own limit on the capability call, forwarded as timeout_ms.
    const CALLER: Duration = Duration::from_secs(30);

    struct Plain(RefCell<Vec<u8>>);
    impl FrameTransport for Plain {
        type Error = ();
        fn write_frame(&self, _: &[u8]) -> Result<(), ()> { unreachable!() }
        fn exchange_frame(&self, frame: &[u8]) -> Result<Vec<u8>, ()> {
            *self.0.borrow_mut() = frame.to_vec();
            Ok(REPLY.to_vec())
        }
    }
    fn read_header(peer: &mut UnixStream) -> u32 {
        let mut raw = [0; 4];
        peer.read_exact(&mut raw).unwrap();
        u32::from_be_bytes(raw)
    }

    // The current CMake export guarantees the timed entry point. The
    // same fixture also runs against older static packages.
    let timed_prefix = option_env!("OA_IPC_PREFIX").is_some_and(|prefix| {
        let targets = Path::new(prefix).join("lib/cmake/abstraction_ipc/abstraction_ipcTargets.cmake");
        std::fs::read_to_string(targets).is_ok_and(|text| {
            text.contains(r#"INTERFACE_COMPILE_DEFINITIONS "ABSTRACTION_IPC_DETAIL_LINK_TIMED""#)
        })
    });
    let capture = EndpointClient::new(Plain(RefCell::new(Vec::new())));
    assert_eq!(capture.describe().unwrap().program, "fixture");
    let plain = capture.transport().0.borrow().clone();
    for capability in [false, true] {
        let path = std::env::temp_dir().join(format!("oa-describe-{}-{}",
            std::process::id(), SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_nanos()));
        let listener = UnixListener::bind(&path).unwrap();
        let end = Instant::now() + CALLER;
        let worker = thread::spawn(move || {
            let (mut peer, _) = listener.accept().expect("typed fixture accept");
            let mut opening = read_header(&mut peer);
            // A channel opening (IPC-S7) is answered with one exchange per
            // connection; the capability bit says whether timeout_ms is read.
            let channel = opening == abstraction_ipc::framing::CHANNEL_OPEN as u32;
            if channel {
                let answer = abstraction_ipc::framing::HELLO_SINGLE as u32 | if capability { abstraction_ipc::framing::CAPABILITY_TIMEOUT as u32 } else { 0 };
                peer.write_all(&answer.to_be_bytes()).unwrap();
                opening = read_header(&mut peer);
            }
            let negotiated = channel || opening == HELLO;
            assert_eq!(negotiated, timed_prefix);
            let header = if opening == HELLO {
                let answer = ACCEPT | if capability { abstraction_ipc::framing::CAPABILITY_TIMEOUT as u32 } else { 0 };
                peer.write_all(&answer.to_be_bytes()).unwrap();
                read_header(&mut peer)
            } else {
                opening
            };
            assert_eq!(header & SESSION != 0, timed_prefix && !channel);
            let length = (header & LENGTH) as usize;
            assert!(length <= 512);
            let mut request = vec![0; length];
            peer.read_exact(&mut request).unwrap();
            peer.write_all(&(REPLY.len() as u32).to_be_bytes()).unwrap();
            peer.write_all(REPLY).unwrap();
            (negotiated, request)
        });
        let endpoint = path.to_str().unwrap();
        let deadline = if capability { Some(end) } else { None };
        let described = Binding::restore(NativeConnector::default(), endpoint, deadline, None, DEFAULT_MAX_FRAME)
            .map_err(Error::Transport)
            .and_then(|binding| EndpointClient::new(binding).describe().map_err(Error::Call));
        let observed = worker.join();
        std::fs::remove_file(&path).unwrap();
        let (hello, request) = observed.unwrap();
        assert_eq!(described.unwrap().program, "fixture");
        assert_eq!(hello, timed_prefix);
        if capability && hello {
            let request = std::str::from_utf8(&request).unwrap();
            let (prefix, remainder) = request.rsplit_once(",\n  \"timeout_ms\": ").unwrap();
            assert_eq!(format!("{prefix}\n}}").as_bytes(), plain.as_slice());
            let remaining: u128 = remainder.strip_suffix("\n}").unwrap().parse().unwrap();
            assert!((1..=CALLER.as_millis()).contains(&remaining));
        } else {
            assert_eq!(request, plain);
        }
    }
}

#[test]
fn explicit_and_reused_expectations_cannot_activate() {
    let expected=ServerExpectation {principal_kind:2,principal:"1000".into(),program:"/fixture/runtime".into()};
    let end=Instant::now()+Duration::from_secs(1);
    let cause=TransportError {status:abstraction_ipc::OPEN_IO_ERROR,transferred:0,message:"absent"};
    let explicit=NativeConnector::verified(expected.clone());
    assert!(!explicit.activate_runtime("resolver",&cause,Some(end),None).unwrap());
    let reused=NativeConnector {server:Some(expected),selected_default:true}
        .select_installed(Some(end),None).unwrap();
    assert!(!reused.selected_default);
    assert!(!reused.activate_runtime("resolver",&cause,Some(end),None).unwrap());
}
#[test]
fn partial_and_untrusted_failures_never_activate() {
    let connector=NativeConnector {server:Some(ServerExpectation {principal_kind:2,
        principal:"1000".into(),program:"/fixture/runtime".into()}),selected_default:true};
    for (status,transferred) in [(abstraction_ipc::IO_ERROR,0),(abstraction_ipc::IO_ERROR,1),
                                (abstraction_ipc::DISCONNECTED,0),(abstraction_ipc::UNTRUSTED,0)] {
        let cause=TransportError {status,transferred,message:"terminal"};
        assert!(!connector.activate_runtime("resolver",&cause,Some(Instant::now()+Duration::from_secs(1)),None).unwrap());
    }
}
#[cfg(not(target_os = "macos"))]
#[test]
fn affirmative_open_failure_reaches_native_budget_validation() {
    let connector=NativeConnector {server:Some(ServerExpectation {principal_kind:if cfg!(windows) {1} else {2},
        principal:if cfg!(windows) {"S-1-5-21-1-2-3-1000".into()} else {"1000".into()},
        program:if cfg!(windows) {r"C:\fixture\runtime.exe".into()} else {"/fixture/runtime".into()}}),selected_default:true};
    let cause=TransportError {status:abstraction_ipc::OPEN_IO_ERROR,transferred:0,message:"initial open"};
    // Native activation refuses an expired budget before selection or effects.
    assert_eq!(connector.activate_runtime("resolver",&cause,Some(Instant::now()),None)
        .unwrap_err().status,abstraction_ipc::TIMEOUT);
    assert!(!connector.activate_runtime("xpc:fixture",&cause,Some(Instant::now()),None).unwrap());
    let cancellation=Cancellation::new().unwrap();
    cancellation.signal();
    for deadline in [None, Some(Instant::now() + Duration::from_secs(1))] {
        assert_eq!(connector.activate_runtime("resolver", &cause, deadline, Some(cancellation.clone())).unwrap_err().status, abstraction_ipc::CANCELLED);
    }
}
