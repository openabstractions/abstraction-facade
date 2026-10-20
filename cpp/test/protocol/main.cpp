#include <abstraction/facade/rec.h>

namespace wire = abstraction::facade;

// This is a dispatcher fixture, not a production C++ server.
struct Provider : wire::Resolver {
    wire::ResolveResult resolve_on_machine(const wire::ResolveRequest&,const std::string&) override {
        throw std::logic_error("named-machine resolution is outside this fixture");
    }
    wire::ResolveResult resolve(const wire::ResolveRequest& request) override {
        if (request.capability != "example.work" || request.contracts.size() != 1)
            throw std::runtime_error("request lost meaning");
        wire::ResolveResult result;
        result.status = abstraction::facade::ResolutionStatus::Unavailable;
        return result;
    }
};

int main() {
    Provider provider;
    wire::ResolverDispatcher transport(provider);
    wire::ResolverClient<wire::ResolverDispatcher> client(transport);
    wire::ResolveRequest request;
    request.capability = "example.work";
    request.contracts = {"example.work/runner@1"};
    request.scope = abstraction::facade::Scope::Any;
    auto result = client.resolve(request);
    if (result.status != "unavailable" || result.reference) return 1;
    try { client.resolve_on_machine(request, "fixture-machine"); return 4; }
    catch (const wire::ServiceError& error) {
        if (error.code != "internal" || error.message != "handler failed") return 5;
    }
    request.scope = wire::Scope{};
    try { client.resolve(request); return 2; }
    catch (const wire::Refusal& refusal) {
        if (std::string_view(refusal.word) != "bad_enum") return 3;
    }
    return 0;
}
