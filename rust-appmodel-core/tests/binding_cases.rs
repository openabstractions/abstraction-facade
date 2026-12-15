// The shared binding cases (testdata/appmodel/binding-cases.json) on the Rust binding.
use crate::{member, text, Answer, AppModelError, Registry};

fn elements(array: &str) -> Vec<String> {
    let inner = array.trim().strip_prefix('[').and_then(|s| s.strip_suffix(']')).expect("array");
    let wrapped = |i: usize| format!("{{\"v\":{}", &inner[i..]);
    let mut out = Vec::new();
    let mut at = 0;
    while at < inner.len() && !inner[at..].trim().is_empty() {
        let probe = wrapped(at);
        let value = member(&probe, "v").expect("element").to_string();
        let offset = inner[at..].find(value.as_str()).expect("element place") + value.len();
        out.push(value);
        at += offset;
        at += inner[at..].find(',').map(|n| n + 1).unwrap_or(inner.len() - at);
    }
    out
}

fn compact(json: &str) -> String {
    json.chars().filter(|c| !c.is_whitespace()).collect()
}

#[test]
fn binding_cases() {
    let spec = std::fs::read_to_string(concat!(env!("CARGO_MANIFEST_DIR"), "/../testdata/appmodel/binding-cases.json")).expect("cases");
    let instance = text(&spec, "instance").unwrap();
    let kind = text(&spec, "kind").unwrap();
    let command = member(&spec, "command").unwrap();
    let (name, class) = (text(command, "name").unwrap(), text(command, "class").unwrap());
    let context_name = text(&spec, "context").unwrap();
    let cases = elements(member(&spec, "cases").unwrap());
    assert_eq!(cases.len(), 6);
    for case in cases {
        let label = text(&case, "name").unwrap();
        let expect = member(&case, "expect").unwrap().to_string();
        let handler = text(&case, "handler");
        let answer_raw = member(&case, "answer").unwrap_or("{}").to_string();
        let answer = Answer {
            outcome: text(&answer_raw, "outcome").unwrap_or_default(),
            reason: text(&answer_raw, "reason").unwrap_or_default(),
            effects: member(&answer_raw, "effects").unwrap_or("").to_string(),
            ..Answer::default()
        };
        let mut app = Registry::new(&instance, &[]).expect("create");
        app.kind(&kind, "{\"type\":\"object\"}").expect("kind");
        let saw = std::rc::Rc::new(std::cell::RefCell::new(String::new()));
        let (seen, mode) = (saw.clone(), handler.clone().unwrap_or_default());
        app.command(&name, &class, move |call| {
            *seen.borrow_mut() = call.arguments.clone();
            match mode.as_str() {
                "throw" => return Err("handler fault".into()),
                "close" => call.close()?,
                _ => {}
            }
            Ok(answer.clone())
        })
        .expect("command");
        let context = app.context(&context_name, || ("[]".into(), "[]".into())).expect("context");
        if handler.is_none() {
            let described = text(&expect, "described").unwrap();
            assert!(app.describe().expect("describe").contains(&described), "{label}");
        } else {
            let arguments = member(&case, "arguments").unwrap_or("{}").to_string();
            let invocation = app.invocation(&context, &arguments, &label).expect("invocation");
            let result = app.call(&name, &invocation);
            if member(&expect, "fault").is_some() {
                assert_eq!(result, Err(AppModelError::Fault), "{label}");
            } else {
                let result = result.expect(&label);
                if let Some(outcome) = text(&expect, "outcome") {
                    assert_eq!(text(&result, "outcome").as_deref(), Some(outcome.as_str()), "{label}: {result}");
                }
                if let Some(reason) = text(&expect, "reason") {
                    assert_eq!(text(&result, "reason").as_deref(), Some(reason.as_str()), "{label}: {result}");
                }
                if let Some(effects) = member(&expect, "effects") {
                    assert_eq!(member(&result, "effects").map(compact), Some(compact(effects)), "{label}: {result}");
                }
                if let Some(arguments) = member(&expect, "saw") {
                    assert_eq!(compact(&saw.borrow()), compact(arguments), "{label}");
                }
            }
        }
        if member(&expect, "closed").is_some() {
            assert!(app.is_closed(), "{label}");
        }
        app.close_context(context).expect("close context");
        if !app.is_closed() {
            app.close().expect("close");
        }
        app.dispose().expect(&label);
    }
}
