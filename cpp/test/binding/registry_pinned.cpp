#include <abstraction/facade/rec.h>
#include <cassert>
int main() {
    namespace f=abstraction::facade;
    const std::string raw=R"json({"declaration":{"name":"fixture","program":"","arguments":[],"endpoint":"tls://fixture.invalid:443","transport":"oa-remote@1","contracts":["abstraction.inference/chat@1"],"activation":"remote","remote":{"server_name":"fixture.invalid","roots":"roots","certificate":"client","key":"key"}},"supported_extensions":[{"profile":"chat","key":"vendor/steps"}],"remote_server_key_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"})json";
    const auto value=f::from_json<f::PinnedDeclaration>(raw);
    const auto roundtrip=f::from_json<f::PinnedDeclaration>(f::to_json(value));
    assert(roundtrip.remote_server_key_sha256==std::string(64,'a'));
    assert(roundtrip.supported_extensions.size()==1);
    assert(roundtrip.supported_extensions[0].key=="vendor/steps");
    try { (void)f::from_json<f::DeclarationWithExtensions>(raw); }
    catch(const f::Refusal& e) { return std::string(e.word)=="unknown_field"?0:2; }
    return 1;
}
