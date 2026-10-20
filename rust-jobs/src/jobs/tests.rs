use super::*;
use std::{cell::RefCell, collections::VecDeque, rc::Rc};
#[derive(Clone)]
struct Replies(Rc<RefCell<VecDeque<Vec<u8>>>>);
impl wire::FrameTransport for Replies {
    type Error = ();
    fn write_frame(&self, _: &[u8]) -> Result<(), ()> {
        panic!("unexpected one-way")
    }
    fn exchange_frame(&self, _: &[u8]) -> Result<Vec<u8>, ()> {
        Ok(self
            .0
            .borrow_mut()
            .pop_front()
            .expect("unexpected extra call"))
    }
}
fn wanted() -> wire::RequestIdentity {
    wire::RequestIdentity {
        key: "key".into(),
        history_epoch: "epoch".into(),
        attempt: 0,
    }
}
fn receipt() -> wire::Receipt {
    wire::Receipt {
        identity: wanted(),
        logical_owner: "owner".into(),
        operation_id: "operation".into(),
        accepted_guarantees: vec!["required".into()],
        history_retention_ms: 1,
    }
}
fn client(replies: Vec<Vec<u8>>) -> Jobs<Replies> {
    Jobs::new(
        Replies(Rc::new(RefCell::new(replies.into()))),
        "owner".into(),
        vec!["required".into()],
    )
    .unwrap()
}
#[test]
fn receipt_owner_identity_guarantees_and_combinations() {
    for change in [0, 1, 2, 3, 4, 5] {
        let c = client(vec![]);
        let mut r = receipt();
        match change {
            0 => r.logical_owner = "forged".into(),
            1 => r.identity.key = "other".into(),
            2 => r.accepted_guarantees.clear(),
            3 => r.accepted_guarantees.push("required".into()),
            4 => r.operation_id.clear(),
            _ => r.history_retention_ms = 0,
        };
        assert!(c
            .acceptance(
                wire::AcceptanceResult {
                    outcome: wire::AcceptanceOutcome::Accepted,
                    receipt: Some(r),
                    reason: String::new(),
                },
                &wanted(),
                &c.required
            )
            .is_err());
        assert_eq!(c.owner(), "owner");
    }
    let c = client(vec![]);
    assert!(c
        .acceptance(
            wire::AcceptanceResult {
                outcome: wire::AcceptanceOutcome::Unknown,
                receipt: Some(receipt()),
                reason: String::new(),
            },
            &wanted(),
            &[]
        )
        .is_err());
    assert_eq!(
        c.acceptance(
            wire::AcceptanceResult {
                outcome: wire::AcceptanceOutcome::Unknown,
                receipt: None,
                reason: String::new(),
            },
            &wanted(),
            &[]
        )
        .unwrap()
        .outcome,
        "unknown"
    );
}
// Hostile wire inputs exercise the generated decoder followed by the typed validator.
fn chunk(offset: i64, total: i64, data: &str, eof: bool, operation: &str) -> Vec<u8> {
    format!(r#"{{"version":1,"service":"abstraction.job/operations@1","method":"ReadResult","ok":true,"payload":{{"value":{{"outcome":"data","chunk":{{"receipt":{{"identity":{{"key":"key","history_epoch":"epoch"}},"logical_owner":"owner","operation_id":"{operation}","accepted_guarantees":["required"],"history_retention_ms":1}},"offset":{offset},"total":{total},"data":"{data}","eof":{eof}}}}}}}}}"#).into_bytes()
}
#[test]
fn copy_bounds_immutability_and_empty() {
    let mut out = Vec::new();
    assert_eq!(
        client(vec![
            chunk(0, 2, "YQ==", false, "operation"),
            chunk(1, 2, "Yg==", true, "operation")
        ])
        .copy_result(&wanted(), &mut out)
        .unwrap(),
        2
    );
    assert_eq!(out, b"ab");
    assert_eq!(
        client(vec![chunk(0, 0, "", true, "operation")])
            .copy_result(&wanted(), &mut Vec::new())
            .unwrap(),
        0
    );
    for second in [
        chunk(1, 3, "Yg==", false, "operation"),
        chunk(1, 2, "Yg==", true, "changed"),
    ] {
        let e = client(vec![chunk(0, 2, "YQ==", false, "operation"), second])
            .copy_result(&wanted(), &mut Vec::new())
            .unwrap_err();
        assert_eq!(e.confirmed, 1);
        assert!(matches!(e.cause, Error::Invalid("result changed")));
    }
    for bad in [
        chunk(0, 1, "", false, "operation"),
        chunk(0, 2, "YQ==", true, "operation"),
        chunk(1, 2, "YQ==", true, "operation"),
    ] {
        assert!(client(vec![bad]).read_result(&wanted(), 0, 1).is_err());
    }
}
struct Fails {
    calls: u8,
}
impl Write for Fails {
    fn write(&mut self, b: &[u8]) -> std::io::Result<usize> {
        self.calls += 1;
        if self.calls == 1 {
            Ok(b.len().min(1))
        } else {
            Err(std::io::ErrorKind::BrokenPipe.into())
        }
    }
    fn flush(&mut self) -> std::io::Result<()> {
        Ok(())
    }
}
#[test]
fn writer_error_retains_confirmed_prefix() {
    let e = client(vec![chunk(0, 2, "YWI=", true, "operation")])
        .copy_result(&wanted(), &mut Fails { calls: 0 })
        .unwrap_err();
    assert_eq!(e.confirmed, 1);
    assert!(matches!(e.cause, Error::Writer(_)));
}
#[test]
fn negative_progress_refused_last_retry_preserved() {
    let c = client(vec![]);
    let mut s = wire::OperationSnapshot {
        receipt: receipt(),
        state: wire::WorkState::Pending,
        progress: wire::WorkProgress { done: 2, total: 1 },
        failure: Some(wire::WorkFailure {
            classification: wire::FailureClass::Retryable,
            message: "last attempt".into(),
            cause: Default::default(),
        }),
        cancellation_requested: false,
        label: String::new(),
        label_derived: false,
        waiting: String::new(),
    };
    assert!(c.snapshot(&s, &wanted(), &c.required).is_ok());
    s.progress.done = -1;
    assert!(c.snapshot(&s, &wanted(), &[]).is_err());
}

#[test]
fn permanent_failure_requires_failed_state() {
    let c = client(vec![]);
    let mut s = wire::OperationSnapshot {
        receipt: receipt(),
        state: wire::WorkState::Pending,
        progress: wire::WorkProgress { done: 0, total: 0 },
        failure: Some(wire::WorkFailure {
            classification: wire::FailureClass::Permanent,
            message: "download attempt failed".into(),
            cause: "digest_mismatch".into(),
        }),
        cancellation_requested: false,
        label: String::new(),
        label_derived: false,
        waiting: String::new(),
    };
    assert!(c.snapshot(&s, &wanted(), &c.required).is_err());
    s.state = wire::WorkState::Running;
    assert!(c.snapshot(&s, &wanted(), &c.required).is_err());
    s.state = wire::WorkState::Failed;
    assert!(c.snapshot(&s, &wanted(), &c.required).is_ok());
    s.failure.as_mut().unwrap().cause = "a_future_cause".into();
    assert!(c.snapshot(&s, &wanted(), &c.required).is_ok());
    s.failure.as_mut().unwrap().classification = wire::FailureClass::Retryable;
    s.state = wire::WorkState::Pending;
    assert!(c.snapshot(&s, &wanted(), &c.required).is_ok());
}

#[test]
fn nondata_copy_preserves_typed_outcome_without_retry() {
    let raw=br#"{"version":1,"service":"abstraction.job/operations@1","method":"ReadResult","ok":true,"payload":{"value":{"outcome":"not_ready"}}}"#.to_vec();
    let e = client(vec![raw])
        .copy_result(&wanted(), &mut Vec::new())
        .unwrap_err();
    assert_eq!(e.confirmed, 0);
    assert!(matches!(e.cause,Error::Outcome(s) if s=="not_ready"));
}

#[test]
fn inventory_continuation_and_gap() {
    let page = |outcome: &str, next: &str, complete: bool| {
        format!(r#"{{"version":1,"service":"abstraction.job/inventory@1","method":"ListWork","ok":true,"payload":{{"value":{{"outcome":"{outcome}","snapshots":[],"next":"{next}","complete":{complete}}}}}}}"#).into_bytes()
    };
    let inv = Inventory(client(vec![
        page("page", "cursor", false),
        page("gap", "", false),
        page("page", "cursor", false),
    ]));
    assert_eq!(inv.list("", 1).unwrap().next, "cursor");
    assert_eq!(inv.list("cursor", 1).unwrap().outcome, "gap");
    assert!(inv.list("cursor", 1).is_err());
}

#[test]
fn fresh_waiting_can_pin_later_but_restore_requires_owner() {
    let binding =
        super::super::Binding::restore(TestConnector, "unused", None, None, 2097152).unwrap();
    let fresh = Jobs::new(binding, String::new(), vec![]).unwrap();
    let waiting = fresh.with_waiting(None, None).unwrap();
    assert!(waiting.owner().is_empty());
    waiting.pin("durable-owner-B").unwrap();
    assert_eq!(fresh.owner(), "durable-owner-B");
    assert!(fresh.pin("implementation-A").is_err());
    assert!(Jobs::restore(TestConnector, "unused", String::new(), vec![], None, None).is_err());
    let restored = Jobs::restore(
        TestConnector,
        "unused",
        "persisted-owner".into(),
        vec![],
        None,
        None,
    )
    .unwrap();
    assert!(restored.pin("another-owner").is_err());
}

#[derive(Clone)]
struct TestConnector;
impl super::super::Connector for TestConnector {
    type Transport = Replies;
    type Cancellation = ();
    fn supports(&self, _: abstraction_facade_service::wire::Scope, _: &str) -> bool {
        true
    }
    fn connect(
        &self,
        _: &str,
        _: Option<std::time::Instant>,
        _: Option<()>,
        _: usize,
    ) -> Result<Replies, ()> {
        Ok(Replies(Rc::new(RefCell::new(VecDeque::new()))))
    }
    fn runtime_endpoint(&self) -> Result<String, ()> {
        Err(())
    }
}

impl abstraction_facade_service::ScopedTransport for Replies {
    type Scoped = Self;
    fn call_scope(&self) -> Result<Self, ()> {
        Ok(self.clone())
    }
}

#[derive(Clone)]
struct BudgetReplies {
    replies: Replies,
    remaining: Option<Rc<std::cell::Cell<u8>>>,
}
impl wire::FrameTransport for BudgetReplies {
    type Error = ();
    fn write_frame(&self, _: &[u8]) -> Result<(), ()> {
        unreachable!()
    }
    fn exchange_frame(&self, frame: &[u8]) -> Result<Vec<u8>, ()> {
        if let Some(remaining) = &self.remaining {
            if remaining.get() == 0 {
                return Err(());
            }
            remaining.set(remaining.get() - 1);
        }
        self.replies.exchange_frame(frame)
    }
}
impl abstraction_facade_service::ScopedTransport for BudgetReplies {
    type Scoped = Self;
    fn call_scope(&self) -> Result<Self, ()> {
        Ok(Self {
            replies: self.replies.clone(),
            remaining: Some(Rc::new(std::cell::Cell::new(1))),
        })
    }
}
#[test]
fn copy_uses_one_transport_scope_and_retains_confirmed_prefix() {
    let transport = BudgetReplies {
        replies: Replies(Rc::new(RefCell::new(
            vec![
                chunk(0, 2, "YQ==", false, "operation"),
                chunk(1, 2, "Yg==", true, "operation"),
            ]
            .into(),
        ))),
        remaining: None,
    };
    let client = Jobs::new(transport, "owner".into(), vec!["required".into()]).unwrap();
    let mut output = Vec::new();
    let error = client.copy_result(&wanted(), &mut output).unwrap_err();
    assert_eq!(error.confirmed, 1);
    assert_eq!(output, b"a");
    assert!(matches!(
        error.cause,
        Error::Call(wire::CallError::Transport(()))
    ));
}
/// The frames a test transport saw, and the replies it still has to give.
type Exchanges = (Vec<String>, VecDeque<Vec<u8>>);
#[derive(Clone)]
struct Recorded(Rc<RefCell<Exchanges>>);
impl wire::FrameTransport for Recorded {
    type Error = ();
    fn write_frame(&self, _: &[u8]) -> Result<(), ()> {
        panic!("unexpected one-way")
    }
    fn exchange_frame(&self, frame: &[u8]) -> Result<Vec<u8>, ()> {
        let mut state = self.0.borrow_mut();
        state.0.push(String::from_utf8(frame.to_vec()).unwrap());
        Ok(state.1.pop_front().expect("unexpected extra call"))
    }
}
// A provider older than SubmitWithExtensions answers unknown_method; the
// client sends the same submission once with Submit. A request without
// extensions sends Submit alone (JOB-A20).
#[test]
fn older_provider_unknown_method_submits_once() {
    let refused = br#"{"version":1,"service":"abstraction.job/acceptance@1","method":"SubmitWithExtensions","ok":false,"payload":{"code":"unknown_method","message":"older provider"}}"#.to_vec();
    let accepted = br#"{"version":1,"service":"abstraction.job/acceptance@1","method":"Submit","ok":true,"payload":{"value":{"outcome":"accepted","receipt":{"identity":{"key":"key","history_epoch":"epoch"},"logical_owner":"owner","operation_id":"operation","accepted_guarantees":["required"],"history_retention_ms":1},"reason":""}}}"#.to_vec();
    let transport = Recorded(Rc::new(RefCell::new((
        Vec::new(),
        vec![refused, accepted.clone(), accepted].into(),
    ))));
    let c = Jobs::new(transport.clone(), "owner".into(), vec!["required".into()]).unwrap();
    let submission = wire::Submission {
        identity: wanted(),
        kind: "download".into(),
        spec: b"{}".to_vec(),
        ..Default::default()
    };
    let r = c
        .submit_with_extensions(wire::SubmissionWithExtensions {
            submission: submission.clone(),
            extensions: [("abstraction.download/schedule@1".to_string(), br#"{"class":"interactive"}"#.to_vec())].into_iter().collect(),
        })
        .unwrap();
    assert_eq!(r.outcome, wire::AcceptanceOutcome::Accepted);
    {
        let sent = &transport.0.borrow().0;
        assert_eq!(sent.len(), 2);
        assert!(sent[0].contains("\"SubmitWithExtensions\"") && sent[0].contains("schedule@1"));
        assert!(sent[1].contains("\"Submit\"") && !sent[1].contains("schedule@1"));
        let identity = |f: &str| {
            f[f.find("\"identity\"").unwrap()..]
                .split('}')
                .next()
                .unwrap()
                .split_whitespace()
                .collect::<String>()
        };
        assert_eq!(identity(&sent[0]), identity(&sent[1]));
    }
    let r = c
        .submit_with_extensions(wire::SubmissionWithExtensions {
            submission,
            extensions: Default::default(),
        })
        .unwrap();
    assert_eq!(r.outcome, wire::AcceptanceOutcome::Accepted);
    let sent = &transport.0.borrow().0;
    assert_eq!(sent.len(), 3);
    assert!(sent[2].contains("\"Submit\""));
}

/// Records the deadline of every connection it opens and answers each with
/// the next reply.
type Opened = (Vec<Option<std::time::Instant>>, VecDeque<Vec<u8>>);
#[derive(Clone)]
struct Deadlines(Rc<RefCell<Opened>>);
impl super::super::Connector for Deadlines {
    type Transport = Replies;
    type Cancellation = ();
    fn supports(&self, _: abstraction_facade_service::wire::Scope, _: &str) -> bool {
        true
    }
    fn connect(&self, _: &str, deadline: Option<std::time::Instant>, _: Option<()>, _: usize) -> Result<Replies, ()> {
        let mut state = self.0.borrow_mut();
        state.0.push(deadline);
        Ok(Replies(Rc::new(RefCell::new(std::mem::take(&mut state.1)))))
    }
    fn runtime_endpoint(&self) -> Result<String, ()> {
        Err(())
    }
}
// A follow carries its wait without an invented exchange deadline.
// An earlier provider's unknown_method reads unsupported.
#[test]
fn follow_budget_validation_and_earlier_provider() {
    let unchanged = br#"{"version":1,"service":"abstraction.job/operations@1","method":"FollowJob","ok":true,"payload":{"value":{"outcome":"unchanged","next":"c1","mechanism":"native"}}}"#.to_vec();
    let connector = Deadlines(Rc::new(RefCell::new((Vec::new(), VecDeque::new()))));
    let binding = abstraction_facade_service::Binding::restore(connector.clone(), "fixed", None, None, 1 << 20).unwrap();
    let jobs = Jobs::new(binding, "owner".into(), vec![]).unwrap();
    connector.0.borrow_mut().1.push_back(unchanged.clone());
    let r = jobs.follow_job(&wanted(), "c1", 20000).unwrap();
    assert_eq!((r.outcome, r.next.as_str()), (wire::WorkObservationOutcome::Unchanged, "c1"));
    let opened = *connector.0.borrow().0.last().unwrap();
    assert_eq!(opened, None);

    let wrong = br#"{"version":1,"service":"abstraction.job/operations@1","method":"FollowWork","ok":true,"payload":{"value":{"outcome":"unchanged","next":"c2","mechanism":"native"}}}"#.to_vec();
    connector.0.borrow_mut().1.push_back(wrong);
    assert!(matches!(jobs.follow_work(&wanted(), "c1", 0), Err(Error::Invalid(_))));

    let refused = br#"{"version":1,"service":"abstraction.job/operations@1","method":"FollowJob","ok":false,"payload":{"code":"unknown_method","message":"older provider"}}"#.to_vec();
    connector.0.borrow_mut().1.push_back(refused);
    let older = jobs.follow_job(&wanted(), "c1", 0).unwrap();
    assert_eq!((older.outcome, older.next.as_str(), older.snapshot.is_none()), (wire::WorkObservationOutcome::Unsupported, "", true));
}

// Inventory preserves its wait and cursor rules without an invented
// exchange deadline. An earlier provider's unknown_method reads
// unsupported; the operator's form keeps the same rule.
#[test]
fn inventory_observations_budget_validation_and_earlier_provider() {
    let connector = Deadlines(Rc::new(RefCell::new((Vec::new(), VecDeque::new()))));
    let binding = abstraction_facade_service::Binding::restore(connector.clone(), "fixed", None, None, 1 << 20).unwrap();
    let inventory = Inventory(Jobs::new(binding, "owner".into(), vec![]).unwrap());
    let reply = |method: &str, body: &str| format!(r#"{{"version":1,"service":"abstraction.job/inventory@1","method":"{method}",{body}}}"#).into_bytes();
    connector.0.borrow_mut().1.push_back(reply("ObserveInventory", r#""ok":true,"payload":{"value":{"outcome":"unchanged","next":"c1"}}"#));
    let r = inventory.observe("c1", 20000).unwrap();
    assert_eq!((r.outcome, r.next.as_str()), (wire::InventoryObservationOutcome::Unchanged, "c1"));
    let opened = *connector.0.borrow().0.last().unwrap();
    assert_eq!(opened, None);
    connector.0.borrow_mut().1.push_back(reply("ObserveInventory", r#""ok":true,"payload":{"value":{"outcome":"changed","next":"c1"}}"#));
    assert!(matches!(inventory.observe("c1", 0), Err(Error::Invalid(_))));
    assert!(matches!(inventory.observe("c1", 30001), Err(Error::Invalid(_))));
    connector.0.borrow_mut().1.push_back(reply("ObserveInventory", r#""ok":false,"payload":{"code":"unknown_method","message":"older provider"}"#));
    let older = inventory.observe("c1", 0);
    assert!(matches!(&older, Err(Error::Outcome(o)) if o == "unsupported"), "{older:?}");

    let operator = |body: &str| {
        let frame = format!(r#"{{"version":1,"service":"abstraction.job/operator@1","method":"ObserveAccountInventory",{body}}}"#).into_bytes();
        wire::JobOperatorClient::new(Replies(Rc::new(RefCell::new(vec![frame].into()))))
    };
    let r = observe_account_inventory(&operator(r#""ok":true,"payload":{"value":{"outcome":"changed","next":"c2"}}"#), "", 0).unwrap();
    assert_eq!((r.outcome, r.next.as_str()), (wire::InventoryObservationOutcome::Changed, "c2"));
    assert!(matches!(observe_account_inventory(&operator(r#""ok":true,"payload":{"value":{"outcome":"forbidden","next":"c2"}}"#), "c1", 0), Err(Error::Invalid(_))));
    assert!(matches!(observe_account_inventory(&operator(r#""ok":false,"payload":{"code":"unknown_method","message":"older"}"#), "c1", 0), Err(Error::Outcome(o)) if o == "unsupported"));
}
