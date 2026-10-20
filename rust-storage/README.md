# Resolved storage content reader

*For Rust applications.*

Install status: source checkout only, version 0.0.0, not published to crates.io.

This optional crate adds `StorageMachine` to the pure facade [`Machine<C>`](https://openabstractions.github.io/reference.html#concept-facade.machine-client).
`resolve_storage(vec![], abstraction_facade_native::Scope::Local)` returns the generated
`wire::ContentReaderClient<Binding<C>>`.
The base connector performs resolution, reference validation, waiting and framing.
Use the separate facade-native crate to select installed native IPC, or supply
another trusted Connector preserving the requested transport guarantees.

```rust
use abstraction_facade_storage::{StorageMachine, wire::ContentReader as _};
use abstraction_facade_native::Scope;
let machine = abstraction_facade_native::discover();
let content = machine.resolve_storage(vec![], Scope::Local).expect("storage");
let opened = content.open("<sha256 digest>".into()).expect("open");
if let Some(resource) = opened.resource {
    let chunk = content.read(resource.handle.clone(), 0, 65536).expect("read");
    content.close(resource.handle).expect("close");
}
```

`open`, `read`, `close` retain explicit generated outcomes. Resources are opaque,
caller-scoped and live only in the selected provider. A caller copies a resource
by reading at most 64 KiB per call from the confirmed offset until a chunk
carries EOF. Cancellation does not close a resource.
Close explicitly, including after revocation. `gap` requires an explicit reopen;
there is no retry or provider switching. Bytes are unverified: the digest names
requested content and callers verify assembled bytes before trusting them.

`resolve_storage_writer(vec![], abstraction_facade_native::Scope::Local)` returns the generated
`wire::ContentWriterClient<Binding<C>>` for the separate content-writer contract;
every call remains subject to the service write policy. An upload is `begin`,
then `append` of at most `wire::MAX_APPEND_BYTES` per call from the upload's
`received` offset, then `commit`. Retain the request identity from
`wire::new_idempotency_key()` before `begin`: beginning again with the same
identity resumes a live upload or returns its committed result.

```rust
use abstraction_facade_storage::{StorageMachine, wire::{self, ContentWriter as _}};
use abstraction_facade_native::Scope;
let writer = abstraction_facade_native::discover().resolve_storage_writer(vec![], Scope::Local).expect("writer");
let (digest, bytes) = ("<sha256 digest>".to_string(), b"content".to_vec());
let request = wire::new_idempotency_key().expect("request id");
let begun = writer.begin(request, digest, bytes.len() as i64).expect("begin");
if let Some(upload) = begun.upload {
    writer.append(upload.handle.clone(), upload.received, bytes[upload.received as usize..].to_vec()).expect("append");
    let committed = writer.commit(upload.handle).expect("commit");
}
```

This crate depends only on the facade core and generated storage protocol. The
protocol depends on the pure shared frame contract. No local store implementation
or native library is required to compile the crate.
