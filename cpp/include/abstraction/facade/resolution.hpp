#pragma once
#include <abstraction/facade/rec.h>
#include <abstraction/facade/activation.hpp>
#include <abstraction/ipc/frame.hpp>
#include <abstraction/facade/bootstrap.hpp>
#include <algorithm>
#include <exception>
#include <memory>
#include <mutex>
#include <cstdlib>
#ifdef _WIN32
#include <abstraction/ipc/process.hpp>
#endif
namespace abstraction::facade {

inline std::string runtime_endpoint() { return bootstrap::runtime_endpoint(); }

// Client-side resolution statuses; the resolver's own refusals keep their words.
inline constexpr std::string_view kRuntimeUnavailable = "runtime_unavailable";
inline constexpr std::string_view kInvalidResolution = "invalid_resolution";
inline constexpr std::string_view kUnsupportedTransport = "unsupported_transport";

// The platform this build targets when the runtime's platform declaration lists
// it as unsupported: "android". Empty on every other platform, including
// "macos": macOS is declared but proceeds to installed-runtime selection
// rather than this early refusal (RESOLUTION.md, "Unsupported platforms").
// Defining ABSTRACTION_FACADE_TARGET_PLATFORM before the first include names
// the target explicitly.
inline std::string_view unsupported_platform() {
#if defined(ABSTRACTION_FACADE_TARGET_PLATFORM)
    const std::string_view target = ABSTRACTION_FACADE_TARGET_PLATFORM;
    return target == "android" ? target : std::string_view();
#elif defined(__ANDROID__)
    return "android";
#else
    return {};
#endif
}

// A resolve call that produced no usable service. status is runtime_unavailable
// when no runtime could be selected, reached or activated, upgrade_in_progress
// when activating the installed runtime was refused during its upgrade (cause
// holds the ActivationError), the resolver's refusal word,
// invalid_resolution for an answer that failed validation, invalid_request for a
// request refused before sending, or unsupported_transport for a reference this
// binding cannot use (scope and transport name it). cause holds the selection,
// transport or activation failure for runtime_unavailable. platform names a platform the
// runtime declares unsupported; that runtime_unavailable has no cause. The
// caller's own cancellation, and a deadline already past when resolution starts,
// stay ipc::FrameError.
class ResolutionError : public std::runtime_error {
public:
    std::string status;
    std::string capability, contract, looked_for;
    std::string scope, transport;
    std::string platform;
    std::exception_ptr cause;

    explicit ResolutionError(std::string status_word)
        : std::runtime_error("service resolution: " + status_word), status(std::move(status_word)) {}
    ResolutionError(std::string status_word, std::string capability_name, std::string contract_name,
                    std::string looked_for_text, std::exception_ptr cause_ptr = nullptr)
        : std::runtime_error(message(status_word, contract_name, capability_name, looked_for_text)),
          status(std::move(status_word)), capability(std::move(capability_name)), contract(std::move(contract_name)),
          looked_for(std::move(looked_for_text)), cause(std::move(cause_ptr)) {}

    // runtime_unavailable on a platform the runtime declares unsupported.
    static ResolutionError for_unsupported_platform(std::string capability_name, std::string contract_name,
                                                    std::string looked_for_text, std::string platform_name) {
        return ResolutionError(PlatformTag{}, std::move(capability_name), std::move(contract_name),
                               std::move(looked_for_text), std::move(platform_name));
    }

    // The resolver's refusal, when status is one.
    std::optional<ResolutionStatus> refusal() const {
        auto word = parse_resolution_status(status);
        if (word && *word != ResolutionStatus::Resolved) return word;
        return std::nullopt;
    }
    // Rethrows the selection or transport failure; returns when there is none.
    void rethrow_cause() const { if (cause) std::rethrow_exception(cause); }

private:
    struct PlatformTag {};
    ResolutionError(PlatformTag, std::string capability_name, std::string contract_name,
                    std::string looked_for_text, std::string platform_name)
        : std::runtime_error(message(std::string(kRuntimeUnavailable), contract_name, capability_name, looked_for_text) +
                             ": no supported OpenAbstractions runtime exists for " + platform_name),
          status(kRuntimeUnavailable), capability(std::move(capability_name)), contract(std::move(contract_name)),
          looked_for(std::move(looked_for_text)), platform(std::move(platform_name)) {}
    static std::string message(const std::string& status, const std::string& contract,
                               const std::string& capability, const std::string& looked_for) {
        return "service resolution: " + status + ": " + contract + " (capability " + capability + ") at " + looked_for;
    }
};

namespace resolution_detail {
inline bool contains(const std::vector<std::string>& values, const std::string& value) {
    return std::find(values.begin(), values.end(), value) != values.end();
}
inline bool distinct(const std::vector<std::string>& values) {
    for (std::size_t i = 0; i < values.size(); ++i) {
        if (values[i].empty() ||
            std::find(values.begin(), values.begin() + i, values[i]) != values.begin() + i)
            return false;
    }
    return true;
}
inline bool satisfies(const std::vector<std::string>& available,
                      const std::vector<std::string>& required) {
    for (const auto& value : required) if (!contains(available, value)) return false;
    return true;
}
}

inline void validate_resolve_request(const ResolveRequest& request) {
    if (request.capability.empty() || request.contracts.empty() ||
        !resolution_detail::distinct(request.contracts) ||
        !resolution_detail::distinct(request.guarantees) ||
        (request.scope != "any" && request.scope != "local" && request.scope != "remote"))
        throw ResolutionError("invalid_request");
}

// Generated codecs check wire shape. Cross-field selection meaning is checked
// before a reference can supply an endpoint to a capability client.
inline void validate_resolve_result(const ResolveRequest& request, const ResolveResult& result) {
    validate_resolve_request(request);
    if (!resolution_detail::contains(kResolutionStatusNames, std::string(wire_name(result.status))))
        throw ResolutionError("invalid_resolution");
    if (result.status != "resolved") {
        if (result.reference) throw ResolutionError("invalid_resolution");
        return;
    }
    if (!result.reference) throw ResolutionError("invalid_resolution");
    const auto& ref = *result.reference;
    if (ref.provider.empty() || ref.capability != request.capability || ref.contract.empty() ||
        !resolution_detail::contains(request.contracts, ref.contract) ||
        (ref.scope != "local" && ref.scope != "remote") ||
        (request.scope != "any" && request.scope != ref.scope) ||
        ref.transport.empty() || ref.endpoint.empty() || ref.endpoint.find('\0') != std::string::npos ||
        !resolution_detail::distinct(ref.guarantees) ||
        !resolution_detail::satisfies(ref.guarantees, request.guarantees))
        throw ResolutionError("invalid_resolution");
}

// looked_for names what resolution tried, for the error a refusal throws.
inline ServiceReference local_binding(const ResolveRequest& request, const ResolveResult& result,
                                      const std::string& looked_for = "an unnamed resolver") {
    const std::string capability = request.capability;
    const std::string contract = request.contracts.empty() ? std::string() : request.contracts.front();
    try {
        validate_resolve_result(request, result);
    } catch (const ResolutionError& e) {
        throw ResolutionError(e.status, capability, contract, looked_for);
    }
    if (result.status != "resolved")
        throw ResolutionError(std::string(wire_name(result.status)), capability, contract, looked_for);
    const auto& ref = *result.reference;
    if ((ref.scope != "local" && ref.scope != "remote") || ref.transport != "oa-framed-local@1") {
        ResolutionError error(std::string(kUnsupportedTransport), capability, contract, looked_for);
        error.scope = std::string(wire_name(ref.scope));
        error.transport = ref.transport;
        throw error;
    }
    return ref;
}

// Default clients select and retain independent installed-server evidence on
// their first call. Explicit endpoints accept an explicit server expectation.
// On Windows, a default client's bind_local that finds the selected
// installation's resolver endpoint absent starts that installation's runtime
// once (see activate_installed) and resolves again within the caller's time. Explicit
// endpoints, explicit server expectations, a refused or untrusted server and
// resolve (observation) never activate.
class ResolutionClient {
public:
    ResolutionClient() : endpoint_(runtime_endpoint()), timeout_(ipc::kNoCallLimit), selection_(std::make_shared<Selection>()) {}
    explicit ResolutionClient(std::string endpoint,
                              std::uint32_t timeout_ms = ipc::kNoCallLimit)
        : endpoint_(std::move(endpoint)), timeout_(timeout_ms) {}

    ResolutionClient with_cancellation(ipc::CancellationToken token) const {
        auto scoped = *this;
        scoped.cancellation_ = std::move(token);
        return scoped;
    }
    ResolutionClient with_server_expectation(std::optional<ipc::ServerExpectation> server) const {
        auto scoped = *this; scoped.server_ = std::move(server); scoped.selection_.reset(); return scoped;
    }
    std::optional<ipc::ServerExpectation> server() const {
        if (!selection_) return server_;
        std::lock_guard<std::mutex> lock(selection_->mutex);
        return selection_->server;
    }
    ipc::CancellationToken cancellation() const {return cancellation_;}
    std::uint32_t timeout() const { return timeout_; }
    // The caller's timeout as an end; kNoCallLimit gives none (IPC-D1).
    ipc::Deadline call_end(ipc::Deadline from) const {
        return timeout_==ipc::kNoCallLimit?ipc::Deadline::max():from+std::chrono::milliseconds(timeout_);
    }
    ResolveResult resolve(const ResolveRequest& request) const {
        return resolve(request, call_end(ipc::Clock::now()));
    }
    ResolveResult resolve(const ResolveRequest& request, ipc::Deadline deadline) const {
        validate_resolve_request(request);
        auto server = selected_server(deadline);
        ipc::FrameTransport transport(endpoint_, deadline, ipc::kDefaultMaxFrame);
        transport = transport.with_cancellation(cancellation_).with_server_expectation(server);
        return resolve(request, transport);
    }
    // Resolves and binds one local reference. Every outcome that yields no
    // service throws ResolutionError naming the capability, the contract and
    // what was looked for; see ResolutionError for the exceptions.
    // An activation without a caller deadline runs within kDefaultActivationBudget,
    // the start's readiness limit; the resolve calls carry only the caller's limit.
    ServiceReference bind_local(const ResolveRequest& request) const {
        const auto started=ipc::Clock::now();
        const auto first=call_end(started);
        const auto budget=selection_&&activation_supported()?std::min(first,started+kDefaultActivationBudget):first;
        return bind_local(request,first,budget);
    }
    ServiceReference bind_local(const ResolveRequest& request, ipc::Deadline deadline) const {
        return bind_local(request, deadline, deadline);
    }
    // Binds a reference saved before a restart again without asking the
    // resolver. The reference must answer request as a resolved one would,
    // and the server expectation is selected as bind_local selects it, so the
    // provider's endpoint is authenticated alike.
    ServiceReference restore_local(const ResolveRequest& request, const ServiceReference& saved,
                                   ipc::Deadline deadline) const {
        const std::string capability = request.capability;
        const std::string contract = request.contracts.empty() ? std::string() : request.contracts.front();
        if (deadline <= ipc::Clock::now()) throw ipc::FrameError("call deadline expired", ipc::Status::Timeout);
        if (const auto platform = unsupported_platform(); selection_ && !platform.empty())
            throw ResolutionError::for_unsupported_platform(capability, contract, looked_for(false), std::string(platform));
        try {
            (void)selected_server(deadline);
        } catch (const ipc::FrameError& e) {
            if (e.status == ipc::Status::Cancelled) throw;
            throw ResolutionError(std::string(kRuntimeUnavailable), capability, contract, looked_for(false), std::current_exception());
        }
        return local_binding(request, ResolveResult{ResolutionStatus::Resolved, saved}, "the saved reference to " + saved.endpoint);
    }
    // What resolution tries: the installed runtime (at its endpoint once selected)
    // or the endpoint this client was given.
    std::string looked_for(bool selected) const {
        if (!selection_) return "the explicit endpoint " + endpoint_;
        return selected ? "the installed runtime at " + endpoint_ : "the installed runtime";
    }
private:
    ServiceReference bind_local(const ResolveRequest& request, ipc::Deadline deadline,
                                ipc::Deadline budget) const {
        const std::string capability = request.capability;
        const std::string contract = request.contracts.empty() ? std::string() : request.contracts.front();
        try {
            validate_resolve_request(request);
        } catch (const ResolutionError& e) {
            throw ResolutionError(e.status, capability, contract, looked_for(false));
        }
        if (deadline <= ipc::Clock::now()) throw ipc::FrameError("call deadline expired", ipc::Status::Timeout);
        if (const auto platform = unsupported_platform(); selection_ && !platform.empty())
            throw ResolutionError::for_unsupported_platform(capability, contract, looked_for(false), std::string(platform));
        std::optional<ipc::ServerExpectation> server;
        try {
            server = selected_server(deadline);
        } catch (const ipc::FrameError& e) {
            if (e.status == ipc::Status::Cancelled) throw;
            throw ResolutionError(std::string(kRuntimeUnavailable), capability, contract, looked_for(false), std::current_exception());
        }
        auto result = resolve_selected(request, deadline, server, true);
        if (!result) {
            try {
                activation_detail::activate_native(*server,budget,cancellation_);
            } catch (const ActivationError& e) {
                const auto status = e.kind == ActivationError::Kind::UpgradeInProgress ? kUpgradeInProgress : kRuntimeUnavailable;
                throw ResolutionError(std::string(status), capability, contract, looked_for(true), std::current_exception());
            }
            // The started runtime answers within the caller's own end, or as
            // long as it answers when the caller set none (IPC-D1).
            result = resolve_selected(request,deadline,server,false);
        }
        return local_binding(request, *result, looked_for(true));
    }
    // Resolves at endpoint_ and reports a failure as ResolutionError. With
    // activatable, an absent resolver endpoint of a selected installation
    // returns nullopt, on the platform whose SDK activates it.
    std::optional<ResolveResult> resolve_selected(const ResolveRequest& request, ipc::Deadline deadline,
                                                  const std::optional<ipc::ServerExpectation>& server, bool activatable) const {
        const std::string capability = request.capability;
        const std::string contract = request.contracts.empty() ? std::string() : request.contracts.front();
        try {
            ipc::FrameTransport transport(endpoint_, deadline, ipc::kDefaultMaxFrame);
            transport = transport.with_cancellation(cancellation_).with_server_expectation(server);
            return resolve(request, transport);
        } catch (const ipc::FrameError& e) {
            if (e.status == ipc::Status::Cancelled) throw;
            const auto override_endpoint=ipc::detail::runtime_endpoint_override();
            if (activatable && selection_ && server && activation_supported() && e.status == ipc::Status::OpenIoError &&
                dynamic_cast<const ipc::detail::PreSendFrameError*>(&e) &&
                override_endpoint.empty() && endpoint_==bootstrap::runtime_endpoint() && ipc::Clock::now()<deadline)
                return std::nullopt;
            throw ResolutionError(std::string(kRuntimeUnavailable), capability, contract, looked_for(true), std::current_exception());
        } catch (const ResolutionError& e) {
            throw ResolutionError(e.status, capability, contract, looked_for(true));
        }
    }
    struct Selection {
        std::mutex mutex;
        std::optional<ipc::ServerExpectation> server;
    };
    std::optional<ipc::ServerExpectation> selected_server(ipc::Deadline deadline) const {
        if (!selection_) return server_;
        {
            std::lock_guard<std::mutex> lock(selection_->mutex);
            if (selection_->server) return selection_->server;
        }
        auto selected = ipc::select_runtime(deadline, cancellation_);
        std::lock_guard<std::mutex> lock(selection_->mutex);
        if (!selection_->server) selection_->server = std::move(selected);
        return selection_->server;
    }
    static ResolveResult resolve(const ResolveRequest& request, ipc::FrameTransport& transport) {
        validate_resolve_request(request);
        ResolverClient<ipc::FrameTransport> client(transport);
        auto result = client.resolve(request);
        validate_resolve_result(request, result);
        return result;
    }
    std::string endpoint_;
    std::uint32_t timeout_;
    ipc::CancellationToken cancellation_;
    std::optional<ipc::ServerExpectation> server_;
    std::shared_ptr<Selection> selection_;
};
// Generated service descriptors carry the authoritative wire name. Legacy wire
// names without a capability/profile split cannot be resolved through this API.
template<class Service>
ResolveRequest service_request(std::vector<std::string> guarantees = {}, Scope scope = Scope::Any) {
    const std::string capability(Service::kCapability), contract(Service::kWireName);
    if (capability.empty() || contract.compare(0, capability.size()+1, capability+"/") != 0)
        throw ResolutionError("invalid_service_descriptor");
    ResolveRequest request{capability, {contract}, std::move(guarantees), scope};
    validate_resolve_request(request);
    return request;
}

// Stable heap ownership keeps the generated client's transport reference valid
// across moves. The generated interface stays usable with any suitable transport.
template<class Service, class Transport>
class BoundService {
    using Client = typename Service::template Client<Transport>;
    struct State {
        ServiceReference reference;
        Transport transport;
        Client client;
        State(ServiceReference r, Transport t)
            : reference(std::move(r)), transport(std::move(t)), client(transport) {}
    };
    std::unique_ptr<State> state_;
public:
    BoundService(ServiceReference reference, Transport transport)
        : state_(std::make_unique<State>(std::move(reference), std::move(transport))) {}
    BoundService(BoundService&&) noexcept = default;
    BoundService& operator=(BoundService&&) noexcept = default;
    BoundService(const BoundService&) = delete;
    BoundService& operator=(const BoundService&) = delete;
    Client* operator->() { return &state_->client; }
    const ServiceReference& reference() const { return state_->reference; }
    // The channel resolution opened: its endpoint, server expectation and cancellation.
    Transport& transport() { return state_->transport; }
    const Transport& transport() const { return state_->transport; }
};

// An explicitly supplied transport owns its identity/scope guarantees. This
// common binder checks the same descriptor and reference selection invariants.
template<class Service, class Transport>
BoundService<Service, Transport> bind_service(const ServiceReference& reference, Transport transport,
        const std::vector<std::string>& guarantees = {}, Scope scope = Scope::Any) {
    auto request = service_request<Service>(guarantees, scope);
    validate_resolve_result(request, ResolveResult{ResolutionStatus::Resolved, reference});
    return {reference, std::move(transport)};
}

template<class Service>
BoundService<Service, ipc::FrameTransport> resolve_service(
        const ResolutionClient& resolver, const std::vector<std::string>& guarantees,
        Scope scope, ipc::Deadline deadline) {
    auto request = service_request<Service>(guarantees, scope);
    auto reference = resolver.bind_local(request, deadline);
    auto transport = ipc::FrameTransport(reference.endpoint, deadline, ipc::kClientMaxFrame)
        .with_cancellation(resolver.cancellation()).with_server_expectation(resolver.server());
    return {std::move(reference), std::move(transport)};
}

// wait_ms is the longest wait one call of the service takes; each call's
// budget is the resolver's call budget plus wait_ms. A resolver without a
// call budget gives its calls none (IPC-D1).
template<class Service>
BoundService<Service, ipc::FrameTransport> resolve_service(
        const ResolutionClient& resolver, const std::vector<std::string>& guarantees = {},
        Scope scope = Scope::Any, std::uint32_t wait_ms = 0) {
    auto request = service_request<Service>(guarantees, scope);
    auto reference = resolver.bind_local(request);
    const auto budget = resolver.timeout() == ipc::kNoCallLimit ? ipc::kNoCallLimit : resolver.timeout() + wait_ms;
    auto transport = ipc::FrameTransport(reference.endpoint, budget, ipc::kClientMaxFrame)
        .with_cancellation(resolver.cancellation()).with_server_expectation(resolver.server());
    return {std::move(reference), std::move(transport)};
}

// restore_service binds a saved reference to Service again after a restart,
// authenticated as resolve_service authenticates a resolved one; the generated
// Machine's restore_binding calls it.
template<class Service>
BoundService<Service, ipc::FrameTransport> restore_service(
        const ResolutionClient& resolver, const ServiceReference& saved,
        const std::vector<std::string>& guarantees = {}) {
    auto request = service_request<Service>(guarantees, Scope::Any);
    auto reference = resolver.restore_local(request, saved, resolver.call_end(ipc::Clock::now()));
    auto transport = ipc::FrameTransport(reference.endpoint, resolver.timeout(), ipc::kClientMaxFrame)
        .with_cancellation(resolver.cancellation()).with_server_expectation(resolver.server());
    return {std::move(reference), std::move(transport)};
}

namespace detail {
// The binding core under the generated Machine (client.hpp): one resolver with
// its server expectation and cancellation, which every typed resolver uses.
template<class Derived>
class MachineCore {
public:
    MachineCore() = default;
    explicit MachineCore(std::string endpoint) : resolver_(std::move(endpoint)) {}
    // One shared waiting token follows resolution into every resulting client.
    Derived with_server_expectation(std::optional<ipc::ServerExpectation> server) const {
        Derived copy = static_cast<const Derived&>(*this);
        static_cast<MachineCore&>(copy).resolver_ = resolver_.with_server_expectation(std::move(server));
        return copy;
    }
    Derived with_cancellation(ipc::CancellationToken token) const {
        Derived copy = static_cast<const Derived&>(*this);
        static_cast<MachineCore&>(copy).resolver_ = resolver_.with_cancellation(std::move(token));
        return copy;
    }
    const ResolutionClient& resolver() const { return resolver_; }
private:
    ResolutionClient resolver_;
};
}  // namespace detail

}
