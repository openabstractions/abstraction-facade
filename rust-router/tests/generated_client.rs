use abstraction_facade_router::{wire, Router};
use std::{cell::RefCell, rc::Rc};
use wire::Router as _;

type Frames = Rc<RefCell<Vec<Vec<u8>>>>;

#[derive(Clone)]
struct Fixed {
    reply: Vec<u8>,
    sent: Frames,
}
impl wire::FrameTransport for Fixed {
    type Error = ();
    fn write_frame(&self, _: &[u8]) -> Result<(), ()> {
        panic!("router methods exchange one framed request")
    }
    fn exchange_frame(&self, frame: &[u8]) -> Result<Vec<u8>, ()> {
        self.sent.borrow_mut().push(frame.to_vec());
        Ok(self.reply.clone())
    }
}

fn fixed(reply: &[u8]) -> (Router<Fixed>, Frames) {
    let sent = Rc::new(RefCell::new(Vec::new()));
    (
        Router::new(Fixed {
            reply: reply.to_vec(),
            sent: sent.clone(),
        }),
        sent,
    )
}

#[test]
fn generated_modalities_uses_the_same_bound_transport_once() {
    let (router, sent) = fixed(br#"{"version":1,"service":"abstraction.router/router@1","method":"Modalities","ok":true,"payload":{"value":{"outcome":"page","modalities":["chat"],"next":"","complete":true}}}"#);
    let page = router
        .client()
        .modalities("opaque-cursor".into(), 7)
        .expect("modalities");
    assert_eq!(page.outcome, wire::ModalityOutcome::Page);
    assert_eq!(page.modalities, ["chat"]);
    let frames = sent.borrow();
    assert_eq!(frames.len(), 1);
    let frame: String = String::from_utf8(frames[0].clone())
        .unwrap()
        .chars()
        .filter(|c| !c.is_whitespace())
        .collect();
    assert!(
        frame.contains("\"service\":\"abstraction.router/router@1\"")
            && frame.contains("\"method\":\"Modalities\"")
            && frame.contains("\"arguments\":{\"cursor\":\"opaque-cursor\",\"limit\":7}")
    );
}

#[test]
fn generated_offer_preserves_the_service_refusal_without_retry() {
    let (router, sent) = fixed(br#"{"version":1,"service":"abstraction.router/router@1","method":"Offer","ok":false,"payload":{"code":"policy_unavailable","message":"policy lookup"}}"#);
    let result = router.client().offer(wire::OfferRequest {
        profile: "chat".into(),
        placement: wire::Placement::Local,
        reserve: 123,
        fresh: false,
    });
    match result {
        Err(wire::CallError::Service(error)) => {
            assert_eq!(error.code, "policy_unavailable");
            assert_eq!(error.message, "policy lookup");
        }
        other => panic!("generated service result changed: {other:?}"),
    }
    let frames = sent.borrow();
    assert_eq!(frames.len(), 1);
    let frame: String = String::from_utf8(frames[0].clone())
        .unwrap()
        .chars()
        .filter(|c| !c.is_whitespace())
        .collect();
    assert!(frame.contains("\"service\":\"abstraction.router/router@1\"")
        && frame.contains("\"method\":\"Offer\"")
        && frame.contains("\"request\":{\"profile\":\"chat\",\"placement\":\"local\",\"reserve\":123,\"fresh\":false}"));
}
