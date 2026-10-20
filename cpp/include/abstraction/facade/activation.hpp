#pragma once
#include <abstraction/ipc/frame.hpp>
#include <chrono>
#include <optional>
#include <stdexcept>
#include <string>
#include <string_view>

namespace abstraction::ipc::detail { struct SessionFunctions; }

namespace abstraction::facade {
inline constexpr std::string_view kUpgradeInProgress="upgrade_in_progress";
inline constexpr std::chrono::milliseconds kDefaultActivationBudget{20000};
class ActivationError:public std::runtime_error {
public:
    enum class Kind { UpgradeInProgress,Refused,Unsupported,NoInstallation,Failed };
    Kind kind;
    ActivationError(Kind value,const std::string& message)
        :std::runtime_error("activate installed runtime: "+message),kind(value){}
};
struct ProfileView {
    bool virtualized=false;
    std::string family;
    std::string to_string() const{return virtualized?"virtualized("+family+")":std::string("real");}
};
// Shared native code derives the primary account's KnownFolder path.
// Unknown proof throws; environment text supplies no profile authority.
inline ProfileView profile_view(){
#ifdef _WIN32
    static const auto view=ipc::detail::current_profile_view();
    return {view.virtualized,view.family};
#else
    return {};
#endif
}
namespace activation_detail {
template<class Lookup>
auto has_activation(int) -> decltype(bool(Lookup::loaded().features)) {
    const auto functions=Lookup::loaded();
    return functions.features && (functions.features()&OA_IPC_FEATURE_RUNTIME_ACTIVATION)!=0;
}
// The earlier installed Identity headers expose the original feature query.
template<class Lookup>
bool has_activation(long) { return (oa_ipc_features()&OA_IPC_FEATURE_RUNTIME_ACTIVATION)!=0; }
}
inline bool activation_supported(){return activation_detail::has_activation<ipc::detail::SessionFunctions>(0);}
namespace activation_detail {
inline void activate_native(const ipc::ServerExpectation& server,ipc::Deadline deadline,
    const ipc::CancellationToken& cancellation={}) {
    if(!activation_supported())throw ActivationError(ActivationError::Kind::Unsupported,"native activation is unavailable");
    int32_t outcome=OA_IPC_ACTIVATION_NONE;
    const auto status=ipc::detail::RuntimeActivationAccess::call(server,deadline,cancellation,outcome);
    if(status==OA_IPC_CANCELLED)throw ipc::FrameError("runtime activation cancelled",ipc::Status::Cancelled);
    if(status!=OA_IPC_OK)throw ActivationError(status==OA_IPC_UNTRUSTED?ActivationError::Kind::NoInstallation:
        ActivationError::Kind::Failed,"native activation failed ("+std::string(ipc::status_name(static_cast<ipc::Status>(status)))+")");
    switch(outcome){
    case OA_IPC_ACTIVATION_REQUEST_COMPLETED:
    case OA_IPC_ACTIVATION_ENDPOINT_PRESENT:return;
    case OA_IPC_ACTIVATION_UPGRADE_IN_PROGRESS:throw ActivationError(ActivationError::Kind::UpgradeInProgress,"an upgrade of the installed runtime is in progress");
    case OA_IPC_ACTIVATION_REFUSED:throw ActivationError(ActivationError::Kind::Refused,"the installed runtime start was refused");
    default:throw ActivationError(ActivationError::Kind::Failed,"native activation returned no completed request");
    }
}
}
// Retains the public entry point; shared native code owns selection, account
// proof, the one child, cancellation and process cleanup.
inline void activate_installed(const ipc::ServerExpectation& server,std::optional<ipc::Deadline> deadline=std::nullopt){
    activation_detail::activate_native(server,deadline.value_or(ipc::Clock::now()+kDefaultActivationBudget));
}
}
