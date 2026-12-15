// Real Facade/FrameTransport calls with inert native ABI receivers. Shared
// native policy and owned-child fixtures live in identity's runtime selection test.
#include <abstraction/ipc/client.h>
#include <algorithm>
#include <chrono>
#include <cstring>
#include <functional>
#include <iostream>
#include <stdexcept>
#include <string>
#include <thread>
#include <vector>
static void require(bool value,const char* message){if(!value)throw std::runtime_error(message);}
struct Scenario {
    bool ready=false,write_failure=false,read_failure=false,retry_failure=false,single_feature=true,open_feature=true;
    oa_ipc_status selection=OA_IPC_OK,opening=OA_IPC_IO_ERROR,activation=OA_IPC_OK,session=OA_IPC_IO_ERROR;
    int32_t outcome=OA_IPC_ACTIVATION_REQUEST_COMPLETED;
    unsigned opens=0,activations=0,writes=0,selection_delay=0;
    unsigned sessions=0;
    size_t sent=0,read_at=0;
    uint32_t activation_ms=0;
    std::vector<uint32_t> open_budgets;
    std::string request,response;
} state;
static std::string(*respond)(const std::string&)=nullptr;
#ifdef _WIN32
static const std::string principal="S-1-5-21-0-0-0-1001",program="C:\\fixture\\openabstractions.exe";
static constexpr uint32_t principal_kind=OA_IPC_PRINCIPAL_WINDOWS_SID;
#else
static const std::string principal="1001",program="/fixture/openabstractions";
static constexpr uint32_t principal_kind=OA_IPC_PRINCIPAL_POSIX_UID;
#endif
static oa_ipc_server_expectation expectation{sizeof(oa_ipc_server_expectation),1,principal_kind,0,
    principal.data(),principal.size(),program.data(),program.size()};
static oa_ipc_status select_native(uint32_t,oa_ipc_cancellation*,oa_ipc_runtime_selection** out){
    if(state.selection_delay)std::this_thread::sleep_for(std::chrono::milliseconds(state.selection_delay));
    *out=state.selection==OA_IPC_OK?reinterpret_cast<oa_ipc_runtime_selection*>(&expectation):nullptr;return state.selection;
}
static const oa_ipc_server_expectation* selected_native(const oa_ipc_runtime_selection*){return &expectation;}
static void release_selection(oa_ipc_runtime_selection*){}
static uint32_t features_native(){
#ifdef __APPLE__
    return OA_IPC_FEATURE_XPC | OA_IPC_FEATURE_SINGLE_EXCHANGE |
        (state.open_feature ? OA_IPC_FEATURE_OPEN_FAILURE : 0);
#else
    return OA_IPC_FEATURE_RUNTIME_ACTIVATION | (state.single_feature ? OA_IPC_FEATURE_SINGLE_EXCHANGE : 0) |
        (state.open_feature ? OA_IPC_FEATURE_OPEN_FAILURE : 0);
#endif
}
static oa_ipc_status activate_native(const oa_ipc_server_expectation* expected,uint32_t timeout,oa_ipc_cancellation*,int32_t* outcome){
    require(expected&&expected->principal_length==principal.size()&&expected->program_length==program.size()&&
        std::string(expected->principal,expected->principal_length)==principal&&
        std::string(expected->program,expected->program_length)==program,"activation preserved selected subject");
    state.activations++;state.activation_ms=timeout;*outcome=state.outcome;
    if(state.activation==OA_IPC_OK&&!state.retry_failure&&(state.outcome==1||state.outcome==2))state.ready=true;
    return state.activation;
}
struct Reply { std::string bytes; };
static oa_ipc_status session_native(const char* endpoint,size_t endpoint_length,uint32_t timeout,oa_ipc_cancellation*,const oa_ipc_server_expectation*,
    const void* frame,size_t length,uint32_t,uint32_t flags,oa_ipc_reply** reply,size_t* sent){
    ++state.sessions;*reply=nullptr;*sent=0;
#ifdef __APPLE__
    *sent=state.sent;return state.session;
#else
    // A transport the test opens on "fixture" sees the scenario's session status.
    if(std::string(endpoint,endpoint_length)=="fixture"){*sent=state.sent;return state.session;}
    // The resolver calls through a channel, the C++ default since 5f07b75e49
    // (RULING-2026-12-12-ipc-transport.md B4), or a single exchange.
    require((flags & ~uint32_t(OA_IPC_CALL_REPORT_OPEN_FAILURE | OA_IPC_CALL_SINGLE_EXCHANGE))==0,"ordinary resolver uses the native session call");
    ++state.opens;state.open_budgets.push_back(timeout);
    if(!state.ready)return state.opening==OA_IPC_IO_ERROR && (flags & OA_IPC_CALL_REPORT_OPEN_FAILURE)
        ? OA_IPC_OPEN_IO_ERROR : state.opening;
    ++state.writes;if(state.write_failure)return OA_IPC_IO_ERROR;
    *sent=length;if(state.read_failure)return OA_IPC_IO_ERROR;
    require(respond!=nullptr,"fixture received a native resolver payload");
    state.request.assign(static_cast<const char*>(frame),length);
    *reply=reinterpret_cast<oa_ipc_reply*>(new Reply{respond(state.request)});return OA_IPC_OK;
#endif
}
static const unsigned char* reply_data_native(const oa_ipc_reply* reply,size_t* size){
    const auto& bytes=reinterpret_cast<const Reply*>(reply)->bytes;*size=bytes.size();
    return reinterpret_cast<const unsigned char*>(bytes.data());
}
static void reply_release_native(oa_ipc_reply* reply){delete reinterpret_cast<Reply*>(reply);}

static oa_ipc_status timed_native(const char*,size_t,uint32_t,oa_ipc_cancellation*,const oa_ipc_server_expectation*,
    const void*,size_t,uint32_t,uint32_t,oa_ipc_retime_fn,void*,oa_ipc_reply**,size_t*){
    throw std::logic_error("activation fixture unexpectedly used a timed call");
}
#ifndef ABSTRACTION_IPC_DETAIL_LINK_TIMED
#define ABSTRACTION_IPC_DETAIL_LINK_TIMED
#endif
#define oa_ipc_select_runtime select_native
#define oa_ipc_selected_server selected_native
#define oa_ipc_runtime_selection_release release_selection
#define oa_ipc_features features_native
#define oa_ipc_activate_runtime activate_native
#define oa_ipc_session_call session_native
#define oa_ipc_session_call_timed timed_native
#define oa_ipc_reply_data reply_data_native
#define oa_ipc_reply_release reply_release_native
#include <abstraction/facade/client.hpp>
#undef oa_ipc_select_runtime
#undef oa_ipc_selected_server
#undef oa_ipc_runtime_selection_release
#undef oa_ipc_features
#undef oa_ipc_activate_runtime
#undef oa_ipc_open
#undef oa_ipc_open_cancelable
#undef oa_ipc_open_verified
#undef oa_ipc_close
#undef oa_ipc_write
#undef oa_ipc_read
#undef oa_ipc_session_call
#undef oa_ipc_session_call_timed
#undef oa_ipc_reply_data
#undef oa_ipc_reply_release
namespace f=abstraction::facade;
namespace ipc=abstraction::ipc;
struct PriorIdentityHeaders;
struct Catalogue:f::Resolver {
    f::ResolveResult resolve_on_machine(const f::ResolveRequest&,const std::string&) override {
        throw std::logic_error("named-machine resolution is outside this fixture");
    }
    f::ResolveResult resolve(const f::ResolveRequest& request) override {
        f::ResolveResult result;result.status=f::ResolutionStatus::Resolved;
        f::ServiceReference ref;ref.provider="fixture";ref.capability=request.capability;ref.contract=request.contracts.front();
        ref.scope=f::Scope::Local;ref.transport="oa-framed-local@1";ref.endpoint="fixture-provider";result.reference=ref;return result;
    }
};
static std::string response(const std::string& frame){Catalogue catalogue;f::ResolverDispatcher dispatcher(catalogue);return dispatcher.exchange_frame(frame);}
static f::ResolutionError unavailable(const std::function<void()>& call){try{call();}catch(const f::ResolutionError& error){return error;}throw std::runtime_error("expected resolution failure");}
static void reset(){state=Scenario{};respond=response;}
static void endpoint_override(const char* value){
#ifdef _WIN32
    require(::SetEnvironmentVariableA("ABSTRACTION_RUNTIME_ENDPOINT",value)!=0,"fixture process endpoint environment");
#else
    require((value ? ::setenv("ABSTRACTION_RUNTIME_ENDPOINT",value,1) : ::unsetenv("ABSTRACTION_RUNTIME_ENDPOINT"))==0,"fixture endpoint environment");
#endif
}
int main(){try{
    require(f::activation_detail::has_activation<PriorIdentityHeaders>(0)==f::activation_supported(),
        "previous Identity headers keep the original activation feature query");
    struct RestoreEndpoint{
        std::optional<std::string> original;
        RestoreEndpoint(){auto value=ipc::detail::runtime_endpoint_override();if(!value.empty())original=std::move(value);endpoint_override(nullptr);}
        ~RestoreEndpoint(){endpoint_override(original?original->c_str():nullptr);}
    } restore;
#ifdef __APPLE__
    // The ordinary Mac path advertises XPC only. Its inert session receiver
    // fails before any service call and never enters installed activation.
    for(auto status:{OA_IPC_IO_ERROR,OA_IPC_UNTRUSTED,OA_IPC_PROOF_UNAVAILABLE,OA_IPC_CANCELLED,OA_IPC_TIMEOUT}){
        reset();state.session=status;bool failed=false;
        try{(void)f::Machine{}.resolve_logging_sink();}catch(const std::exception&){failed=true;}
        require(failed&&state.sessions==1&&!state.activations&&!state.opens,"Mac XPC failure never activates or preopens a stream");
    }
    reset();bool unsupported=false;
    try{f::activate_installed(ipc::ServerExpectation{principal_kind,principal,program});}
    catch(const f::ActivationError& error){unsupported=error.kind==f::ActivationError::Kind::Unsupported;}
    require(unsupported&&!state.activations&&!state.sessions&&!state.opens,"Mac explicit activation remains unsupported");
#else
    reset();state.open_feature=false;unavailable([]{(void)f::Machine{}.resolve_logging_sink();});
    require(state.opens==1&&!state.activations,"old native open-phase feature supplies no activation proof");
    reset();state.open_feature=false;state.ready=true;(void)f::Machine{}.resolve_logging_sink();
    require(state.opens==1&&!state.activations,"old open-phase feature still permits ordinary calls");
    for(auto outcome:{OA_IPC_ACTIVATION_REQUEST_COMPLETED,OA_IPC_ACTIVATION_ENDPOINT_PRESENT}){
        reset();state.outcome=outcome;(void)f::Machine{}.resolve_logging_sink();
        require(state.opens==2&&state.activations==1,"one native activation and one verified retry; no empty preopen");
    }
    reset();state.selection_delay=25;(void)f::Machine{}.resolve_logging_sink();
    require(state.activation_ms>15000&&state.activation_ms<19990,"default20s budget began before selection");
    reset();state.selection_delay=20;
    (void)f::Machine{}.resolve_logging_sink({},f::Scope::Any,ipc::Clock::now()+std::chrono::milliseconds(750));
    require(state.activation_ms>0&&state.activation_ms<740&&state.open_budgets.back()<=state.activation_ms,"retry keeps original caller budget");
    for(auto status:{OA_IPC_UNTRUSTED,OA_IPC_PROOF_UNAVAILABLE,OA_IPC_CANCELLED,OA_IPC_TIMEOUT}){
        reset();state.opening=status;try{(void)f::Machine{}.resolve_logging_sink();}catch(const std::exception&){}
        require(!state.activations,"non-absence/proof/cancel/timeout never activates");
    }
    for(auto writing:{true,false}){
        reset();state.ready=true;state.write_failure=writing;state.read_failure=!writing;
        unavailable([]{(void)f::Machine{}.resolve_logging_sink();});require(!state.activations,"write/read failure never activates or replays");
    }
    reset();unavailable([]{(void)f::Machine("explicit").resolve_logging_sink();});require(!state.activations,"explicit endpoint never activates");
    reset();unavailable([]{(void)f::Machine{}.with_server_expectation(ipc::ServerExpectation{principal_kind,principal,program}).resolve_logging_sink();});
    require(!state.activations,"explicit subject never activates");
    reset();endpoint_override("fixture-override");unavailable([]{(void)f::Machine{}.resolve_logging_sink();});
    require(!state.activations,"environment endpoint override never activates");endpoint_override(nullptr);
    reset();state.selection=OA_IPC_UNTRUSTED;unavailable([]{(void)f::Machine{}.resolve_logging_sink();});require(!state.activations&&!state.opens,"missing selection never opens or activates");
    reset();state.retry_failure=true;unavailable([]{(void)f::Machine{}.resolve_logging_sink();});require(state.activations==1&&state.opens==2,"failed retry never activates twice");
    for(auto outcome:{OA_IPC_ACTIVATION_UPGRADE_IN_PROGRESS,OA_IPC_ACTIVATION_REFUSED,OA_IPC_ACTIVATION_NONE}){
        reset();state.outcome=outcome;auto error=unavailable([]{(void)f::Machine{}.resolve_logging_sink();});
        require(state.activations==1&&state.opens==1,"refused activation has no retry");
        require(error.status==(outcome==OA_IPC_ACTIVATION_UPGRADE_IN_PROGRESS?f::kUpgradeInProgress:f::kRuntimeUnavailable),"closed outcome mapping");
    }
#endif
    for(auto status:{OA_IPC_IO_ERROR,OA_IPC_OPEN_IO_ERROR})for(auto sent:{size_t(0),size_t(1)}){
        reset();state.session=status;state.sent=sent;bool marker=false;
        try{ipc::FrameTransport("fixture",100).with_sessions().exchange_frame("fixed");}
        catch(const ipc::FrameError& error){marker=dynamic_cast<const ipc::detail::PreSendFrameError*>(&error)!=nullptr;}
        require(marker==(status==OA_IPC_OPEN_IO_ERROR),"only native open-phase status supplies pre-send classification");
    }
    reset();state.session=OA_IPC_IO_ERROR;
    try{ipc::FrameTransport("fixture",100).with_sessions().exchange_frame("");require(false,"empty error succeeded");}
    catch(const ipc::FrameError& error){require(!dynamic_cast<const ipc::detail::PreSendFrameError*>(&error),"empty error inferred pre-send from zero count");}
    std::cout<<"PASS shared native activation boundary, original deadline, one retry, and zero-sent classification (inert ABI)\n";
    return 0;
}catch(const std::exception& error){std::cerr<<error.what()<<'\n';return 1;}}
