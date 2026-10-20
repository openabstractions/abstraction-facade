namespace * abstraction.facade.distribution

// Public release inputs for independently built adopters.

encoding json {
 escape="minimal"
 indent="2"
 map_keys="utf8-bytes"
 numbers="integer-decimal"
 opaque="verbatim"
 terminator="newline"
 duplicate_keys="refuse"
 depth_limit="64"
}
refusal {
 1: malformed(stage="grammar")
 2: bad_string(stage="grammar")
 3: number_spelling(stage="grammar")
 4: wrong_type(stage="grammar")
 5: depth_exceeded(stage="grammar")
 6: duplicate_key(stage="grammar")
 7: duplicate_field(stage="structure")
 8: unknown_field(stage="structure")
 9: missing_field(stage="structure")
 10: trailing_bytes(stage="document")
}

struct CorePin {
 1: required i32 schema
 2: required string version
 3: required string release
 4: required PinnedSetup setup
 5: required list<PinnedModule> modules
 6: required list<PinnedAsset> assets
}(unknown_fields="refuse",document="true")

struct PinnedSetup {
 1: required string name
 2: required string url
 3: required string sha256
 4: required i64 bytes
 5: required SetupSigner signer
}(unknown_fields="refuse")

struct SetupSigner {
 1: required string subject
 2: required string sha1
 3: required string sha256
 4: required string issuer
}(unknown_fields="refuse")

struct PinnedModule {
 1: required string module
 2: required string version
 3: required string sum
 4: required string gomodsum
}(unknown_fields="refuse")

struct PinnedAsset {
 1: required string name
 2: required string kind
 3: required string url
 4: required string sha256
 5: required i64 bytes
 6: optional string package(omit="zero")
 7: optional string version(omit="zero")
 8: optional string surface(omit="zero")
}(unknown_fields="refuse")
