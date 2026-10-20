//! The Rust snippet under "Adopt in one line" in abstraction-logging's
//! README.md compiles against this crate with its default features
//! (designs/0.9.0/logging.md L2). With OA_IPC_PREFIX naming a static
//! abstraction_ipc prefix the snippet is built and linked; without one it is
//! type-checked (OA_IPC_CHECK_ONLY=1).
use std::path::Path;
use std::process::Command;

const MARKER: &str = "<!-- adoption: rust -->";

fn snippet(readme: &str) -> &str {
    let after = &readme[readme.find(MARKER).expect("the README's rust adoption marker") + MARKER.len()..];
    let fence = after.trim_start();
    assert!(fence.starts_with("```rust\n") || fence.starts_with("```rust\r\n"), "the marker is followed by a rust block");
    let body = &fence[fence.find('\n').unwrap() + 1..];
    &body[..body.find("```").expect("the rust block closes")]
}

#[test]
fn readme_adoption_snippet_compiles() {
    let crate_dir = Path::new(env!("CARGO_MANIFEST_DIR"));
    let readme = std::fs::read_to_string(crate_dir.join("../../abstraction-logging/README.md")).unwrap();
    let code = snippet(&readme);
    assert!(code.contains("abstraction_facade_logging::start("), "the snippet adopts through start:\n{code}");

    let scratch = Path::new(env!("CARGO_TARGET_TMPDIR")).join("readme-adoption");
    std::fs::create_dir_all(scratch.join("src")).unwrap();
    let dependency = crate_dir.display().to_string().replace('\\', "/");
    std::fs::write(
        scratch.join("Cargo.toml"),
        format!("[package]\nname=\"readme-adoption\"\nversion=\"0.0.0\"\nedition=\"2021\"\n[workspace]\n[dependencies]\nabstraction-facade-logging={{path=\"{dependency}\"}}\n"),
    )
    .unwrap();
    std::fs::write(scratch.join("src/main.rs"), code).unwrap();

    let linked = std::env::var_os("OA_IPC_PREFIX").is_some_and(|v| !v.is_empty());
    let mut cargo = Command::new(env!("CARGO"));
    cargo
        .arg(if linked { "build" } else { "check" })
        .args(["--offline", "-j", "2", "--manifest-path"])
        .arg(scratch.join("Cargo.toml"))
        .env("CARGO_TARGET_DIR", Path::new(env!("CARGO_TARGET_TMPDIR")).join("readme-target"));
    if !linked {
        cargo.env("OA_IPC_CHECK_ONLY", "1");
    }
    let out = cargo.output().unwrap();
    assert!(out.status.success(), "the README snippet does not compile:\n{}", String::from_utf8_lossy(&out.stderr));
}
