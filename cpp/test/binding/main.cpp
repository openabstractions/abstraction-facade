#include <future>
#include "log_record.hpp"
#include <abstraction/facade/client.hpp>
#include <abstraction/job/recipes/job_recipes.h>
#include <functional>
#include <iostream>
#include <sstream>
#include <type_traits>
#ifdef _WIN32
#define NOMINMAX
#include <windows.h>
#include <thread>
#include <atomic>
#endif
namespace f = abstraction::facade;
namespace job_api = abstraction::job::acceptance;
void require(bool value) { if (!value) throw std::runtime_error("test assertion failed"); }
f::ResolveRequest request() {
    f::ResolveRequest q; q.capability="abstraction.logging";
    q.contracts={"abstraction.logging/sink@1"}; q.guarantees={"event-write@1"};q.scope=abstraction::facade::Scope::Any;return q;
}
f::ResolveResult resolved(const f::ResolveRequest& q, const std::string& endpoint="selected") {
    f::ResolveResult r;r.status=abstraction::facade::ResolutionStatus::Resolved;
    f::ServiceReference ref;ref.provider="policy-first";ref.capability=q.capability;
    ref.contract=q.contracts[0];ref.guarantees=q.guarantees;ref.scope=abstraction::facade::Scope::Local;
    ref.transport="oa-framed-local@1";ref.endpoint=endpoint;r.reference=ref;return r;
}
template<class Fn> void refusal(const std::string& status, Fn fn) {
    try { fn(); } catch (const f::ResolutionError& e) {require(e.status==status);return;}
    throw std::runtime_error("expected resolution refusal: "+status);
}
void semantics() {
    auto q=request();auto good=resolved(q);
    require(f::local_binding(q,good).endpoint=="selected");
    for (const auto& status : f::kResolutionStatusNames) {
        if(status=="resolved")continue;
        f::ResolveResult denied;denied.status=f::parse_resolution_status(status).value();
        refusal(status,[&]{f::local_binding(q,denied);});
        denied.reference=good.reference;
        refusal("invalid_resolution",[&]{f::local_binding(q,denied);});
    }
    const std::vector<std::function<void(f::ResolveResult&)>> corrupt={
      [](auto&r){r.reference.reset();},[](auto&r){r.status=f::ResolutionStatus{};},
      [](auto&r){r.reference->provider="";},[](auto&r){r.reference->capability="other";},
      [](auto&r){r.reference->contract="abstraction.logging/sink@2";},
      [](auto&r){r.reference->guarantees.clear();},[](auto&r){r.reference->guarantees.push_back("event-write@1");},
      [](auto&r){r.reference->endpoint="";},[](auto&r){r.reference->endpoint=std::string("a\0b",3);},
      [](auto&r){r.reference->scope=abstraction::facade::Scope::Any;}
    };
    for(const auto& edit:corrupt){auto bad=good;edit(bad);refusal("invalid_resolution",[&]{f::local_binding(q,bad);});}
    auto bad=good;bad.reference->transport="https";refusal("unsupported_transport",[&]{f::local_binding(q,bad);});
    bad=good;bad.reference->scope=abstraction::facade::Scope::Remote;require(f::local_binding(q,bad).endpoint==good.reference->endpoint);
    q.scope=abstraction::facade::Scope::Local;refusal("invalid_resolution",[&]{f::local_binding(q,bad);});
    q=request();q.contracts.push_back(q.contracts[0]);refusal("invalid_request",[&]{f::validate_resolve_request(q);});
}
#ifdef _WIN32
// Private single-frame named-pipe fixture. No production C++ listener is supplied.
class SingleFrame {
    HANDLE pipe_;std::thread worker_;std::exception_ptr error_;
    static void io(HANDLE p, void* bytes, DWORD count, bool write) {
        auto* b=static_cast<char*>(bytes);
        while(count){DWORD n=0;BOOL ok=write?WriteFile(p,b,count,&n,nullptr):ReadFile(p,b,count,&n,nullptr);
          if(!ok||!n)throw std::runtime_error("fixture pipe I/O failed");b+=n;count-=n;}
    }
    // Reads one request header as a receiver that serves one exchange per
    // connection (IPC-S1, IPC-S6, IPC-S7): it answers a channel opening or a
    // hello and reads the plain header that follows, and declines a session
    // opening with 0. C++ clients open channels by default since 5f07b75e49.
    static unsigned plain_header(HANDLE p) {
        auto word=[&]{unsigned char h[4];io(p,h,4,false);return (unsigned(h[0])<<24)|(unsigned(h[1])<<16)|(unsigned(h[2])<<8)|h[3];};
        auto put=[&](unsigned v){unsigned char h[4]={static_cast<unsigned char>(v>>24),static_cast<unsigned char>(v>>16),static_cast<unsigned char>(v>>8),static_cast<unsigned char>(v)};io(p,h,4,true);};
        unsigned h=word();
        if(h==0xBFFFFFFEu){put(0x60000000u);h=word();}  // channel_open: one exchange per connection (IPC-S7)
        else if(h==0xBFFFFFFFu){put(1u<<29);h=word();}
        else if(h&0x80000000u){put(0);h&=0x3FFFFFFFu;}
        return h;
    }
public:
    std::string endpoint;
    explicit SingleFrame(std::function<std::string(const std::string&)> fn, unsigned exchanges=1) {
        static std::atomic<unsigned> serial{0};
        endpoint=R"(\\.\pipe\oa-resolution-binding-)"+std::to_string(GetCurrentProcessId())+"-"+std::to_string(++serial);
        pipe_=CreateNamedPipeA(endpoint.c_str(),PIPE_ACCESS_DUPLEX,PIPE_TYPE_BYTE|PIPE_WAIT,1,1<<20,1<<20,0,nullptr);
        require(pipe_!=INVALID_HANDLE_VALUE);
        worker_=std::thread([this,fn,exchanges]{try{for(unsigned exchange=0;exchange<exchanges;++exchange){
          if(!ConnectNamedPipe(pipe_,nullptr)&&GetLastError()!=ERROR_PIPE_CONNECTED)throw std::runtime_error("connect fixture");
          auto n=plain_header(pipe_);require(n<=abstraction::ipc::kClientMaxFrame);
          std::string frame(n,'\0');io(pipe_,frame.data(),n,false);auto reply=fn(frame);
          if(!reply.empty()){n=static_cast<unsigned>(reply.size());unsigned char rh[4]={static_cast<unsigned char>(n>>24),static_cast<unsigned char>(n>>16),static_cast<unsigned char>(n>>8),static_cast<unsigned char>(n)};io(pipe_,rh,4,true);io(pipe_,reply.data(),n,true);FlushFileBuffers(pipe_);}
          DisconnectNamedPipe(pipe_);
        }}catch(...){error_=std::current_exception();DisconnectNamedPipe(pipe_);}});
    }
    ~SingleFrame(){if(worker_.joinable()){CancelSynchronousIo(worker_.native_handle());worker_.join();}CloseHandle(pipe_);}
    void finish(){worker_.join();if(error_)std::rethrow_exception(error_);}
};
struct ResolverFixture:f::Resolver {
    f::ResolveResult resolve_on_machine(const f::ResolveRequest&,const std::string&) override {
        throw std::logic_error("named-machine resolution is outside this fixture");
    }
    std::string capability,contract,endpoint;
    bool defaults=false;
    f::ResolveResult resolve(const f::ResolveRequest& q)override {
        require(q.capability==capability&&q.contracts==std::vector<std::string>{contract});
        require(defaults ? (q.guarantees.empty()&&q.scope=="any") : (q.guarantees==std::vector<std::string>{"required@1"}&&q.scope=="local"));
        return resolved(q,endpoint);
    }
};
struct JobFixture:job_api::RecoverableAcceptance {
 job_api::HistoryWindow get_history_window()override{job_api::HistoryWindow h;h.logical_owner="owner";h.history_epoch="epoch";h.minimum_retention_ms=60000;return h;}
 job_api::AcceptanceResult submit(const job_api::Submission& s)override{
   require(s.identity.key=="explicit-key"&&s.spec.size()>750000);
   require(f::resolution_detail::contains(s.required_guarantees,"required@1"));
   job_api::AcceptanceResult r;r.outcome=abstraction::job::acceptance::AcceptanceOutcome::Accepted;job_api::Receipt receipt;
   receipt.identity=s.identity;receipt.logical_owner="owner";receipt.operation_id="original-op";
   receipt.accepted_guarantees=s.required_guarantees;receipt.history_retention_ms=60000;r.receipt=receipt;return r;
 }
 job_api::AcceptanceResult reconcile(const job_api::RequestIdentity&)override{job_api::AcceptanceResult r;r.outcome=abstraction::job::acceptance::AcceptanceOutcome::Unknown;return r;}
 job_api::CancellationResult cancel_work(const job_api::RequestIdentity&)override{job_api::CancellationResult r;r.outcome=abstraction::job::acceptance::CancellationOutcome::Requested;return r;}
 job_api::SetAcceptance submit_set(const job_api::JobSet&)override{throw std::logic_error("unexpected submit_set in job fixture");}
 job_api::AcceptanceResult submit_with_extensions(const job_api::SubmissionWithExtensions&)override{throw std::logic_error("unexpected submit_with_extensions in job fixture");}
};
namespace jr=abstraction::job::recipes;
// A channel to a fixture service that no resolution selected.
abstraction::ipc::FrameTransport job_transport(const std::string& endpoint){return abstraction::ipc::FrameTransport(endpoint,5000,abstraction::ipc::kClientMaxFrame);}
template<class Fn> void step_refused(Fn fn){try{fn();}catch(const jr::StepError&){return;}throw std::runtime_error("expected a short call refusal");}
void weak_job_receipts() {
 SingleFrame selected([&](const std::string& frame){
  auto v=job_api::detail::service_payload(frame);job_api::AcceptanceResult result;result.outcome=abstraction::job::acceptance::AcceptanceOutcome::Accepted;
  job_api::Receipt r;r.identity.key="key";r.identity.history_epoch="epoch";r.logical_owner="owner";r.operation_id="op";r.history_retention_ms=60000;result.receipt=r;
  std::string raw;job_api::detail::OARecoverableAcceptanceSubmitResult p;p.value=result;job_api::detail::enc_oa_recoverable_acceptance_submit_result(raw,p,1);
  return job_api::detail::service_reply(v,raw,nullptr);
 });
 auto transport=job_transport(selected.endpoint);
 jr::SubmitInput in;in.guarantees={"required@1"};in.submission.identity.key="key";in.submission.identity.history_epoch="epoch";in.submission.kind="test";
 step_refused([&]{jr::submit(transport,in);});
 selected.finish();
}
void job_owner_consistency() {
 SingleFrame selected([&](const std::string& frame){
  auto v=job_api::detail::service_payload(frame);std::string raw;
  if(v.method=="GetHistoryWindow") {job_api::detail::OARecoverableAcceptanceGetHistoryWindowResult p;p.value.logical_owner="original-owner";p.value.history_epoch="epoch";p.value.minimum_retention_ms=60000;job_api::detail::enc_oa_recoverable_acceptance_get_history_window_result(raw,p,1);}
  else {job_api::detail::OARecoverableAcceptanceReconcileResult p;p.value.outcome=abstraction::job::acceptance::AcceptanceOutcome::Accepted;job_api::Receipt r;r.identity.key="key";r.identity.history_epoch="epoch";r.logical_owner="different-owner";r.operation_id="op";r.history_retention_ms=60000;p.value.receipt=r;job_api::detail::enc_oa_recoverable_acceptance_reconcile_result(raw,p,1);}
  return job_api::detail::service_reply(v,raw,nullptr);
 },2);
 auto transport=job_transport(selected.endpoint);
 jr::ReconcileInput in;in.identity.key="key";in.identity.history_epoch="epoch";in.owner="original-owner";
 step_refused([&]{jr::reconcile(transport,in);});
 selected.finish();
}
void job_binding() {
 JobFixture provider;job_api::RecoverableAcceptanceDispatcher dispatcher(provider);
 SingleFrame selected([&](const std::string& frame){require(frame.size()>1048576);return dispatcher.exchange_frame(frame);});
 ResolverFixture catalogue;catalogue.capability="abstraction.job";catalogue.contract="abstraction.job/acceptance@1";catalogue.endpoint=selected.endpoint;
 f::ResolverDispatcher resolver(catalogue);
 SingleFrame bootstrap([&](const std::string& frame){return resolver.exchange_frame(frame);});
 auto client=f::Machine(bootstrap.endpoint).resolve_job_acceptance({"required@1"},abstraction::facade::Scope::Local);
 bootstrap.finish();
 // The resolved binding names the endpoint a caller persists for restart recovery.
 require(client.reference().endpoint==selected.endpoint);
 auto& transport=client.transport();
 jr::SubmitInput in;in.guarantees={"required@1"};
 in.submission.identity.key="explicit-key";in.submission.identity.history_epoch="epoch";
 in.submission.kind="download";in.submission.spec.assign(800000,'x');
 auto result=jr::submit(transport,in);require(result.receipt&&result.receipt->operation_id=="original-op"&&result.owner=="owner");
 require(in.submission.required_guarantees.empty());
 selected.finish();
 {
  const std::string absent=R"(\\.\pipe\oa-absent-jobs-)"+std::to_string(GetCurrentProcessId());
  bool named=false;
  try{auto t=abstraction::ipc::FrameTransport(absent,1000,abstraction::ipc::kClientMaxFrame);job_api::RecoverableAcceptanceClient<abstraction::ipc::FrameTransport>(t).get_history_window();}
  catch(const abstraction::ipc::FrameError&e){const std::string what=e.what();named=what.find("connect "+absent+": no runtime accepted the connection")!=std::string::npos;}
  if(!named)throw std::runtime_error("absent job endpoint was not named");
 }
 for(const auto& status:std::vector<std::string>{"forbidden","unavailable","remote","wrong-transport"}) {
  SingleFrame service([&](const std::string& frame){auto v=f::detail::service_payload(frame);f::detail::OAResolverResolveResult payload;
    f::ResolveRequest q;q.capability="abstraction.job";q.contracts={"abstraction.job/acceptance@1"};q.scope=abstraction::facade::Scope::Any;
    if(status=="remote"||status=="wrong-transport"){payload.value=resolved(q);if(status=="remote")payload.value.reference->scope=f::Scope::Remote;else payload.value.reference->transport="https";}
    else payload.value.status=f::parse_resolution_status(status).value();
    std::string raw;f::detail::enc_oa_resolver_resolve_result(raw,payload,1);return f::detail::service_reply(v,raw,nullptr);});
  if(status==abstraction::facade::Scope::Remote) { f::Machine(service.endpoint).resolve_job_acceptance(); }
  else refusal(status=="wrong-transport"?"unsupported_transport":status,[&]{f::Machine(service.endpoint).resolve_job_acceptance();});service.finish();
 }
}
void selected_endpoints(bool defaults=false) {
    for(const std::string cap:{"logging","config","router"}) {
        std::string method;
        SingleFrame selected([&](const std::string& frame){
          // Decode through the capability's own generated dispatcher/client format.
          if(cap=="logging") {
            auto v=abstraction::logging::detail::service_payload(frame);require(v.service=="abstraction.logging/sink@1"&&v.method=="Write");
            method=v.method;return std::string{};
          }
          if(cap=="config") {
            auto v=abstraction::config::detail::service_payload(frame);require(v.service=="abstraction.config/reader@1"&&v.method=="Read");method=v.method;
            abstraction::config::detail::OAConfigReaderReadResult payload;payload.value.stamp="selected-config";
            std::string raw;abstraction::config::detail::enc_oa_config_reader_read_result(raw,payload,1);
            return abstraction::config::detail::service_reply(v,raw,nullptr);
          }
          auto v=abstraction::router::detail::service_payload(frame);require(v.service=="abstraction.router/router@1"&&v.method=="Hosts");method=v.method;
          abstraction::router::detail::OARouterHostsResult payload;payload.value.doubled={"selected-router"};
          std::string raw;abstraction::router::detail::enc_oa_router_hosts_result(raw,payload,1);
          return abstraction::router::detail::service_reply(v,raw,nullptr);
        });
        ResolverFixture provider;provider.capability="abstraction."+cap;provider.endpoint=selected.endpoint;
        provider.defaults=defaults;
        provider.contract=provider.capability+(cap=="logging"?"/sink@1":cap=="config"?"/reader@1":"/router@1");
        f::ResolverDispatcher dispatcher(provider);
        SingleFrame bootstrap([&](const std::string& frame){return dispatcher.exchange_frame(frame);});
        f::Machine machine(bootstrap.endpoint);
        if(cap=="logging")(defaults?machine.resolve_logging_sink():machine.resolve_logging_sink({"required@1"},abstraction::facade::Scope::Local))->write(binding_test::record_of(1,"selected logging"));
        if(cap=="config")require((defaults?machine.resolve_config_reader():machine.resolve_config_reader({"required@1"},abstraction::facade::Scope::Local))->read({}).stamp=="selected-config");
        if(cap=="router")require((defaults?machine.resolve_router()->hosts(false).doubled:machine.resolve_router({"required@1"},abstraction::facade::Scope::Local)->hosts(false).doubled)==std::vector<std::string>{"selected-router"});
        bootstrap.finish();selected.finish();require(!method.empty());
    }
    for(const std::string cap:{"logging","config","router"})
    for(const std::string status:{"forbidden","not_ready","unavailable"}) {
      SingleFrame bootstrap([&](const std::string& frame){auto v=f::detail::service_payload(frame);f::detail::OAResolverResolveResult payload;payload.value.status=f::parse_resolution_status(status).value();std::string raw;f::detail::enc_oa_resolver_resolve_result(raw,payload,1);return f::detail::service_reply(v,raw,nullptr);});
      refusal(status,[&]{f::Machine m(bootstrap.endpoint);if(cap=="logging")m.resolve_logging_sink();else if(cap=="config")m.resolve_config_reader();else m.resolve_router();});bootstrap.finish();
    }
    SingleFrame forged([](const std::string& frame){auto v=f::detail::service_payload(frame);f::detail::OAResolverResolveResult payload;payload.value=resolved(request());payload.value.reference->contract="wrong-contract";std::string raw;f::detail::enc_oa_resolver_resolve_result(raw,payload,1);return f::detail::service_reply(v,raw,nullptr);});
    refusal("invalid_resolution",[&]{f::Machine(forged.endpoint).resolve_logging_sink();});forged.finish();
}
template<class Fn> void timeout(Fn fn) {
    try { fn(); } catch(const abstraction::ipc::FrameError& e) {
        require(e.status==abstraction::ipc::Status::Timeout);return;
    }
    throw std::runtime_error("expected shared call budget exhaustion");
}
// RULING-2026-12-22-call-budget.md decision 3: a call without a limit
// outlives the old default budget, and ends by the caller's cancellation or
// the connection's close.
void calls_without_a_limit() {
    namespace ipc=abstraction::ipc;
    {
        SingleFrame late([](const std::string& frame){
            std::this_thread::sleep_for(std::chrono::milliseconds(ipc::kDefaultCallBudgetMs+1000));return frame;});
        require(ipc::FrameTransport(late.endpoint,ipc::kNoCallLimit).with_sessions(false).exchange_frame("late")=="late");
        late.finish();
    }
    {
        std::promise<void> read;auto arrived=read.get_future();std::promise<void> release;auto ended=release.get_future();
        SingleFrame held([&](const std::string&){read.set_value();ended.wait();return std::string{};});
        ipc::CancellationSource source;
        std::thread stop([&]{arrived.wait();source.cancel();});
        bool cancelled=false;
        try{ipc::FrameTransport(held.endpoint,ipc::kNoCallLimit).with_sessions(false).with_cancellation(source.token()).exchange_frame("held");}
        catch(const ipc::FrameError& e){cancelled=e.status==ipc::Status::Cancelled;}
        stop.join();release.set_value();held.finish();
        require(cancelled);
    }
    {
        SingleFrame closing([](const std::string&){return std::string{};});  // reads the request, closes, no reply
        bool ended=false;
        try{ipc::FrameTransport(closing.endpoint,ipc::kNoCallLimit).with_sessions(false).exchange_frame("closed");}
        catch(const ipc::FrameError& e){ended=e.status==ipc::Status::Disconnected||e.status==ipc::Status::IoError;}
        closing.finish();
        require(ended);
    }
}
void call_budgets() {
    using namespace std::chrono_literals;
    for(const std::string cap:{"logging","config","router"}) {
        // Each leg fits 800ms independently; their combined delay exceeds it.
        for(bool limited:{false,true}) {
            SingleFrame selected([&](const std::string& frame){
                std::this_thread::sleep_for(500ms);
                if(cap=="logging")return std::string{};
                if(cap=="router") {
                    auto v=abstraction::router::detail::service_payload(frame);
                    abstraction::router::detail::OARouterHostsResult payload;payload.value.doubled={"budget-router"};
                    std::string raw;abstraction::router::detail::enc_oa_router_hosts_result(raw,payload,1);
                    return abstraction::router::detail::service_reply(v,raw,nullptr);
                }
                auto v=abstraction::config::detail::service_payload(frame);
                abstraction::config::detail::OAConfigReaderReadResult payload;payload.value.stamp="budget-config";
                std::string raw;abstraction::config::detail::enc_oa_config_reader_read_result(raw,payload,1);
                return abstraction::config::detail::service_reply(v,raw,nullptr);
            });
            ResolverFixture provider;provider.capability="abstraction."+cap;provider.endpoint=selected.endpoint;
            provider.contract=provider.capability+(cap=="logging"?"/sink@1":cap=="config"?"/reader@1":"/router@1");
            f::ResolverDispatcher dispatcher(provider);
            SingleFrame bootstrap([&](const std::string& frame){std::this_thread::sleep_for(500ms);return dispatcher.exchange_frame(frame);});
            f::Machine machine(bootstrap.endpoint);
            const auto deadline=abstraction::ipc::Clock::now()+(limited?800ms:2000ms);
            auto invoke=[&]{
                if(cap=="logging")machine.resolve_logging_sink({"required@1"},abstraction::facade::Scope::Local,deadline)->write(binding_test::record_of(1,"budget"));
                else if(cap=="router")require(machine.resolve_router({"required@1"},abstraction::facade::Scope::Local,deadline)->hosts(false).doubled==std::vector<std::string>{"budget-router"});
                else require(machine.resolve_config_reader({"required@1"},abstraction::facade::Scope::Local,deadline)->read({}).stamp=="budget-config");
            };
            if(limited)timeout(invoke);else invoke();
            bootstrap.finish();
            if(!limited)selected.finish(); // A timed-out peer can close before the reply write.
        }
        // The ordinary accessor remains reusable and resolves only once.
        SingleFrame selected([&](const std::string& frame){
            if(cap=="logging")return std::string{};
            if(cap=="router") {
                auto v=abstraction::router::detail::service_payload(frame);
                abstraction::router::detail::OARouterHostsResult payload;payload.value.doubled={"budget-router"};
                std::string raw;abstraction::router::detail::enc_oa_router_hosts_result(raw,payload,1);
                return abstraction::router::detail::service_reply(v,raw,nullptr);
            }
            auto v=abstraction::config::detail::service_payload(frame);
            abstraction::config::detail::OAConfigReaderReadResult payload;payload.value.stamp="reusable";
            std::string raw;abstraction::config::detail::enc_oa_config_reader_read_result(raw,payload,1);
            return abstraction::config::detail::service_reply(v,raw,nullptr);
        },2);
        ResolverFixture provider;provider.capability="abstraction."+cap;provider.endpoint=selected.endpoint;
        provider.contract=provider.capability+(cap=="logging"?"/sink@1":cap=="config"?"/reader@1":"/router@1");
        f::ResolverDispatcher dispatcher(provider);
        SingleFrame bootstrap([&](const std::string& frame){return dispatcher.exchange_frame(frame);});
        f::Machine machine(bootstrap.endpoint);
        if(cap=="logging"){auto logger=machine.resolve_logging_sink({"required@1"},abstraction::facade::Scope::Local);logger->write(binding_test::record_of(1,"one"));logger->write(binding_test::record_of(1,"two"));}
        else if(cap=="router"){auto router=machine.resolve_router({"required@1"},abstraction::facade::Scope::Local);require(router->hosts(false).doubled==std::vector<std::string>{"budget-router"});require(router->hosts(false).doubled==std::vector<std::string>{"budget-router"});}
        else {auto config=machine.resolve_config_reader({"required@1"},abstraction::facade::Scope::Local);require(config->read({}).stamp=="reusable");require(config->read({}).stamp=="reusable");}
        bootstrap.finish();selected.finish();
    }
}

#include "cancellation_cases.hpp"
#include "config_editor_cases.hpp"
#include "status_cases.hpp"
#endif
int main(int argc,char**argv){try{
 if(argc==2&&std::string(argv[1])=="--default-runtime-endpoint") {std::cout<<abstraction::facade::runtime_endpoint()<<"\n";return 0;}
 if(argc==5&&std::string(argv[1])=="--runtime"&&std::string(argv[3])=="--jobs") {
   namespace jr=abstraction::job::recipes;
   auto jobs=f::Machine(argv[2]).resolve_job_acceptance({"abstraction.job/reconciliation@1"});
   auto history=jobs->get_history_window();
   auto& transport=jobs.transport();
   jr::SubmitInput in;in.guarantees={"abstraction.job/reconciliation@1"};in.owner=history.logical_owner;
   in.submission.identity.key=argv[4];in.submission.identity.history_epoch=history.history_epoch;
   in.submission.kind="download";const std::string spec=R"({"source":"test"})";
   in.submission.spec.assign(spec.begin(),spec.end());
   const auto accepted=jr::submit(transport,in);require(accepted.receipt&&accepted.owner==history.logical_owner);
   const auto recovered=jr::reconcile(transport,{in.submission.identity,accepted.owner}).result;require(recovered.outcome=="accepted"&&recovered.receipt);
   require(recovered.receipt->operation_id==accepted.receipt->operation_id&&recovered.receipt->logical_owner==accepted.receipt->logical_owner);
   require(recovered.receipt->accepted_guarantees==accepted.receipt->accepted_guarantees);
   std::cout<<job_api::encode(recovered);return 0;
 }
 if(argc==3&&std::string(argv[1])=="--observe") {
   auto result=f::Machine(argv[2]).observe();
   std::string raw;f::detail::enc_runtime_observation(raw,result.observation,0);std::cout<<raw<<"\n";
   if(result.error)std::rethrow_exception(result.error);
   return 0;
 }
 if(argc==3&&std::string(argv[1])=="--runtime") {
   f::Machine machine(argv[2]);
   machine.resolve_logging_sink()->write(binding_test::record_of(1,"cpp-resolved-log"));
   machine.resolve_config_reader()->read({});
   std::cout<<"C++ runtime resolution passed\n";return 0;
 }
 if(argc!=1)throw std::runtime_error("usage: facade_binding_consumer [--default-runtime-endpoint | --runtime endpoint [--jobs caller-key]]");
 f::Machine legacy = {}; // preserve legacy default initialization
 (void)legacy;
 semantics();
#ifdef _WIN32
 binding_cancellation();
 config_editor();
 status_observation();
 call_budgets();
 calls_without_a_limit();
 selected_endpoints();
 selected_endpoints(true);
 job_binding();
 weak_job_receipts();
 job_owner_consistency();
#endif
 std::cout<<"resolution binding checks passed\n";return 0;}catch(const std::exception&e){std::cerr<<e.what()<<'\n';return 1;}}
