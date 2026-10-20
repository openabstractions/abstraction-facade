//! members = "one" (RULINGS-2026-11-24-generated-only.md, 2; FAC-M33): the
//! generated decoder refuses an Envelope with no member or two with
//! member_count at byte 0.
use abstraction_facade_appmodel::{decode, decode_envelope_document, internal::decode_envelope_at, Envelope, JsonRecord};

const JOB: &str = r#""job": {"instance": "i1", "job": "j1"}"#;
const REVEAL: &str = r#""reveal": {"context": {"instance": "i1", "context": "w1", "epoch": "e1"}, "entities": ["9"], "style": "frame"}"#;

#[test]
fn an_envelope_holds_exactly_one_member() {
    for doc in ["{}\n".to_string(), format!("{{{REVEAL}, {JOB}}}\n")] {
        let refused = decode(doc.as_bytes()).expect_err("refused");
        assert_eq!((refused.word, refused.offset), ("member_count", 0), "{doc}");
        let refused = decode_envelope_document(doc.as_bytes()).expect_err("refused");
        assert_eq!((refused.word, refused.offset), ("member_count", 0), "{doc}");
        let refused = Envelope::from_json(doc.as_bytes()).expect_err("refused");
        assert_eq!((refused.word, refused.offset), ("member_count", 0), "{doc}");
        // decode_envelope_at reads an envelope inside another record.
        decode_envelope_at(doc.as_bytes(), 0, 1000).expect("the _at decoder leaves the count to its caller");
    }
    let one = decode(format!("{{{JOB}}}\n").as_bytes()).expect("one member");
    assert_eq!(one.job.expect("job").instance, "i1");
    let one = decode_envelope_document(format!("{{{JOB}}}").as_bytes()).expect("one member");
    assert_eq!(one.job.expect("job").instance, "i1");
    let one = Envelope::from_json(format!("{{{JOB}}}").as_bytes()).expect("one member");
    assert_eq!(one.job.expect("job").instance, "i1");
}
