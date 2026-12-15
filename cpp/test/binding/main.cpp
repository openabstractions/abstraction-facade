#include <future>
#include "log_record.hpp"
#include <abstraction/facade/client.hpp>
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
          auto n=plain_header(pipe_);require(n<=f::JobsClient::kMaxFrameBytes);
          std::string frame(n,'\0');io(pipe_,frame.data(),n,false);auto reply=fn(frame);
          if(!reply.empty()){n=static_cast<unsigned>(reply.size());unsigned char rh[4]={static_cast<unsigned char>(n>>24),static_cast<unsigned char>(n>>16),static_cast<unsigned char>(n>>8),static_cast<unsigned char>(n)};io(pipe_,rh,4,true);io(pipe_,reply.data(),n,true);FlushFileBuffers(pipe_);}
          DisconnectNamedPipe(pipe_);
        }}catch(...){error_=std::current_exception();DisconnectNamedPipe(pipe_);}});
    }
    ~SingleFrame(){if(worker_.joinable()){CancelSynchronousIo(worker_.native_handle());worker_.join();}CloseHandle(pipe_);}
    void finish(){worker_.join();if(error_)std::rethrow_exception(error_);}
};
struct OperationsFixture : f::job_api::OperationControl {
    f::job_api::ObservationResult observation;
    f::job_api::ResultRead result;
    f::job_api::ResultLink link;
    f::job_api::RequestIdentity linked_identity;
    std::string destination;
    f::job_api::ObservationResult observe_work(const f::job_api::RequestIdentity&) override {return observation;}
    f::job_api::WorkObservation follow_work(const f::job_api::RequestIdentity&, const std::string&, const std::int64_t&) override {
        throw std::logic_error("unexpected follow_work in operation fixture");
    }
    f::job_api::WorkObservation follow_job(const f::job_api::RequestIdentity&, const std::string&, const std::int64_t&) override {
        throw std::logic_error("unexpected follow_job in operation fixture");
    }
    f::job_api::ResultRead read_result(const f::job_api::RequestIdentity&,const std::int64_t&,const std::int64_t&) override {return result;}
    f::job_api::ResultLink link_result(const f::job_api::RequestIdentity& id,const std::string& path) override {
        linked_identity=id;destination=path;return link;
    }
    f::job_api::InventoryPage children(const f::job_api::RequestIdentity&,const std::string&) override {
        throw std::logic_error("unexpected children in operation fixture");
    }
    f::job_api::WorkTree tree(const f::job_api::RequestIdentity&) override {
        throw std::logic_error("unexpected tree in operation fixture");
    }
};
void job_operations() {
    namespace a=f::job_api;
    const a::RequestIdentity id{"key","epoch"};
    a::Receipt receipt;receipt.identity=id;receipt.logical_owner="owner";receipt.operation_id="op";
    receipt.history_retention_ms=1000;receipt.accepted_guarantees={"required@1"};
    OperationsFixture initial;
    initial.observation.outcome=abstraction::job::acceptance::ObservationOutcome::Observed;
    a::OperationSnapshot snapshot;snapshot.receipt=receipt;snapshot.state=abstraction::job::acceptance::WorkState::Pending;snapshot.progress.done=2;snapshot.progress.total=1;
    a::WorkFailure failure;failure.classification=abstraction::job::acceptance::FailureClass::Retryable;failure.message="last attempt";snapshot.failure=failure;
    initial.observation.snapshot=snapshot;
    initial.result.outcome=abstraction::job::acceptance::ResultOutcome::Data;a::ResultChunk chunk;chunk.receipt=receipt;chunk.offset=0;chunk.total=3;chunk.data={0,10,255};chunk.eof=true;initial.result.chunk=chunk;
    auto probe=[&](OperationsFixture fixture,bool observation,bool reject){
      a::OperationControlDispatcher dispatch(fixture);
      SingleFrame pipe([&](const std::string& frame){return dispatch.exchange_frame(frame);});
      f::JobsClient client(pipe.endpoint,5000,{"required@1"},"owner");
      bool refused=false;
      try {if(observation){auto value=client.observe_work(id);require(value.snapshot.has_value());}
           else {auto value=client.read_result(id,0,3);require(value.chunk&&value.chunk->data==std::vector<std::uint8_t>({0,10,255}));}}
      catch(const a::ServiceError&){refused=true;}
      require(refused==reject);pipe.finish();
    };
    probe(initial,true,false);probe(initial,false,false);
    {auto fixture=initial;fixture.observation.snapshot->state=abstraction::job::acceptance::WorkState::Failed;fixture.observation.snapshot->failure->classification=abstraction::job::acceptance::FailureClass::Permanent;
     fixture.observation.snapshot->failure->cause="digest_mismatch";probe(fixture,true,false);}
    {auto fixture=initial;fixture.observation.snapshot->state=abstraction::job::acceptance::WorkState::Failed;fixture.observation.snapshot->failure->classification=abstraction::job::acceptance::FailureClass::Permanent;
     fixture.observation.snapshot->failure->cause="a_future_cause";probe(fixture,true,false);}
    std::vector<std::function<void(OperationsFixture&)>> bad_observation={
      [](auto&f){f.observation.snapshot.reset();},
      [](auto&f){f.observation.outcome=abstraction::job::acceptance::ObservationOutcome::Unknown;},
      [](auto&f){f.observation.snapshot->progress.done=-1;},
      [](auto&f){f.observation.snapshot->progress.total=-1;},
      [](auto&f){f.observation.snapshot->receipt.identity.key="other";},
      [](auto&f){f.observation.snapshot->receipt.logical_owner="other";},
      [](auto&f){f.observation.snapshot->receipt.accepted_guarantees.clear();},
      [](auto&f){f.observation.snapshot->receipt.identity.attempt=1;},
      [](auto&f){f.observation.snapshot->failure->classification=abstraction::job::acceptance::FailureClass::Permanent;}
    };
    for(auto edit:bad_observation){auto fixture=initial;edit(fixture);probe(fixture,true,true);}
    std::vector<std::function<void(OperationsFixture&)>> bad_chunk={
      [](auto&f){f.result.chunk.reset();},[](auto&f){f.result.outcome=abstraction::job::acceptance::ResultOutcome::NotReady;},
      [](auto&f){f.result.chunk->offset=1;},[](auto&f){f.result.chunk->total=-1;},
      [](auto&f){f.result.chunk->total=2;},[](auto&f){f.result.chunk->total=4;},
      [](auto&f){f.result.chunk->eof=false;},
      [](auto&f){f.result.chunk->data.clear();f.result.chunk->eof=false;},
      [](auto&f){f.result.chunk->data.resize(65537);},
      [](auto&f){f.result.chunk->receipt.identity.history_epoch="other";},
      [](auto&f){f.result.chunk->receipt.logical_owner="other";},
      [](auto&f){f.result.chunk->receipt.accepted_guarantees.clear();}
    };
    for(auto edit:bad_chunk){auto fixture=initial;edit(fixture);probe(fixture,false,true);}
    f::JobsClient unused("unused");
    for(auto bounds:std::vector<std::pair<std::int64_t,std::int64_t>>{{-1,1},{0,0},{0,65537}}){
      bool refused=false;try{unused.read_result(id,bounds.first,bounds.second);}catch(const a::ServiceError&e){refused=e.code=="invalid_request";}require(refused);
    }
    auto expired=unused.with_deadline(abstraction::ipc::Clock::now()-std::chrono::seconds(1));
    try{expired.observe_work(id);throw std::runtime_error("expired observation sent");}catch(const abstraction::ipc::FrameError&e){require(e.status==abstraction::ipc::Status::Timeout);}
}
// A follow is answered after its wait, so the client's exchange lasts the
// call budget plus wait_ms; a caller's absolute deadline still ends it first.
template<class Fn> void timeout(Fn fn);
void job_follow_budget() {
    using namespace std::chrono_literals;
    namespace a=f::job_api;
    struct Held : OperationsFixture {
        a::WorkObservation held(const std::string& after) {
            std::this_thread::sleep_for(600ms);
            a::WorkObservation r;r.outcome=a::WorkObservationOutcome::Unchanged;r.next=after;r.mechanism=a::WorkObservationMechanism::Native;return r;
        }
        a::WorkObservation follow_work(const a::RequestIdentity&,const std::string& after,const std::int64_t& wait_ms) override {require(wait_ms==1000);return held(after);}
        a::WorkObservation follow_job(const a::RequestIdentity&,const std::string& after,const std::int64_t& wait_ms) override {require(wait_ms==1000);return held(after);}
    } fixture;
    a::OperationControlDispatcher dispatch(fixture);
    unsigned calls=0; // The third caller has gone when its reply is ready.
    SingleFrame pipe([&](const std::string& frame){auto reply=dispatch.exchange_frame(frame);return ++calls==3?std::string{}:reply;},3);
    const a::RequestIdentity id{"key","epoch"};
    f::JobsClient client(pipe.endpoint,200,{},"owner");
    require(client.follow_job(id,"c1",1000).outcome==a::WorkObservationOutcome::Unchanged);
    require(client.follow_work(id,"c1",1000).next=="c1");
    timeout([&]{client.with_deadline(abstraction::ipc::Clock::now()+300ms).follow_job(id,"c1",1000);});
    pipe.finish();
}
// An inventory observation is a follow: its exchange lasts the call budget
// plus wait_ms. Its cursor rule holds, and an earlier provider's
// unknown_method throws unsupported. The operator's form keeps the same rule.
void job_inventory_observations() {
    using namespace std::chrono_literals;
    namespace a=f::job_api;
    static_assert(!std::is_abstract_v<f::JobInventoryClient>,"JobInventoryClient must implement the generated inventory contract");
    struct Held : a::JobInventory {
        a::InventoryObservation reply;bool older=false;
        a::InventoryPage list_work(const std::string&,const std::int64_t&) override {throw std::logic_error("unexpected list_work");}
        a::InventoryObservation observe_inventory(const std::string&,const std::int64_t& wait_ms) override {
            if(older)throw a::ServiceError("unknown_method","older provider");
            if(wait_ms==1000)std::this_thread::sleep_for(600ms);
            return reply;
        }
    } fixture;
    fixture.reply.outcome=a::InventoryObservationOutcome::Unchanged;fixture.reply.next="c1";
    a::JobInventoryDispatcher dispatch(fixture);
    SingleFrame pipe([&](const std::string& frame){return dispatch.exchange_frame(frame);},4);
    f::JobInventoryClient client(pipe.endpoint,200);
    require(client.observe_inventory("c1",1000).next=="c1");
    fixture.reply.next="c2";
    bool refused=false;try{client.observe_inventory("c1",0);}catch(const a::ServiceError&e){refused=e.code=="invalid_observation";}require(refused);
    fixture.reply.outcome=a::InventoryObservationOutcome::Changed;
    require(client.observe_inventory("",0).next=="c2");
    fixture.older=true;
    refused=false;try{client.observe_inventory("c1",0);}catch(const a::ServiceError&e){refused=e.code=="unsupported";}require(refused);
    refused=false;try{client.observe_inventory("c1",30001);}catch(const a::ServiceError&e){refused=e.code=="invalid_observation";}require(refused);
    pipe.finish();

    struct Operator : a::JobOperator {
        a::InventoryObservation reply;bool older=false;
        a::InventoryPage list_account_work(const std::string&,const std::int64_t&) override {throw std::logic_error("unexpected");}
        a::OperatorCancellation cancel_operation(const std::string&) override {throw std::logic_error("unexpected");}
        a::WorkUnitPage list_account_units(const std::string&,const std::int64_t&) override {throw std::logic_error("unexpected");}
        a::WorkTree read_account_unit(const std::string&) override {throw std::logic_error("unexpected");}
        a::OperatorIntent pause_operation(const std::string&) override {throw std::logic_error("unexpected");}
        a::OperatorIntent resume_operation(const std::string&) override {throw std::logic_error("unexpected");}
        a::InventoryObservation observe_account_inventory(const std::string&,const std::int64_t&) override {
            if(older)throw a::ServiceError("unknown_method","older provider");
            return reply;
        }
    } account;
    account.reply.outcome=a::InventoryObservationOutcome::Changed;account.reply.next="c2";
    require(f::observe_account_inventory(account,"",0).next=="c2");
    account.reply.outcome=a::InventoryObservationOutcome::Forbidden;
    refused=false;try{f::observe_account_inventory(account,"c1",0);}catch(const a::ServiceError&e){refused=e.code=="invalid_observation";}require(refused);
    account.older=true;
    refused=false;try{f::observe_account_inventory(account,"c1",0);}catch(const a::ServiceError&e){refused=e.code=="unsupported";}require(refused);
}
void job_links() {
    namespace a=f::job_api;
    static_assert(!std::is_abstract_v<f::JobsClient>,"JobsClient must implement the generated operation contract");
    const a::RequestIdentity id{"key","epoch"};
    std::string destination=R"(C:\fixture\result)";
    a::Receipt receipt;receipt.identity=id;receipt.logical_owner="owner";receipt.operation_id="op";
    receipt.history_retention_ms=1000;receipt.accepted_guarantees={"required@1"};
    a::ResultLink linked;linked.outcome=a::LinkOutcome::Linked;linked.receipt=receipt;linked.size=3;
    auto probe=[&](a::ResultLink reply,bool reject){
        OperationsFixture fixture;fixture.link=reply;
        a::OperationControlDispatcher dispatch(fixture);
        SingleFrame pipe([&](const std::string& frame){
            require(a::detail::service_payload(frame).method=="LinkResult");return dispatch.exchange_frame(frame);
        });
        f::JobsClient client(pipe.endpoint,5000,{"required@1"},"owner");
        bool refused=false;
        try {
            auto value=client.link_result(id,destination);
            require(value.outcome==reply.outcome&&value.size==reply.size&&value.receipt.has_value()==reply.receipt.has_value());
            if(value.receipt)require(value.receipt->operation_id==receipt.operation_id);
        } catch(const a::ServiceError& e){require(e.code=="invalid_result"||e.code=="invalid_acceptance");refused=true;}
        pipe.finish();require(refused==reject);
        require(fixture.destination==destination&&fixture.linked_identity.key==id.key&&fixture.linked_identity.history_epoch==id.history_epoch&&fixture.linked_identity.attempt==id.attempt);
    };
    probe(linked,false);
    {auto saved=destination;destination=std::string(4096,'x');probe(linked,false);destination=saved;}
    for(auto outcome:{a::LinkOutcome::NotReady,a::LinkOutcome::Unavailable,a::LinkOutcome::Unsupported,a::LinkOutcome::Unknown,
                      a::LinkOutcome::Forbidden,a::LinkOutcome::Invalid,a::LinkOutcome::Exists,a::LinkOutcome::OtherVolume,
                      a::LinkOutcome::NoHardLinks,a::LinkOutcome::Remote}){
        a::ResultLink refused;refused.outcome=outcome;probe(refused,false);
    }
    const std::vector<std::function<void(a::ResultLink&)>> malformed={
        [](auto& r){r.receipt.reset();},[](auto& r){r.size=-1;},
        [](auto& r){r.receipt->identity.key="other";},[](auto& r){r.receipt->identity.history_epoch="other";},
        [](auto& r){r.receipt->identity.attempt=1;},
        [](auto& r){r.receipt->logical_owner="other";},[](auto& r){r.receipt->accepted_guarantees.clear();}
    };
    for(auto edit:malformed){auto reply=linked;edit(reply);probe(reply,true);}
    {auto reply=linked;reply.outcome=a::LinkOutcome::Remote;reply.size=0;probe(reply,true);}
    {a::ResultLink reply;reply.outcome=a::LinkOutcome::Remote;reply.size=1;probe(reply,true);}
    f::JobsClient unused("unused");
    for(auto bad:std::vector<a::RequestIdentity>{{"","epoch"},{"key",""},{"key","epoch",-1}}){
        bool refused=false;try{unused.link_result(bad,destination);}catch(const a::ServiceError& e){refused=e.code=="invalid_submission";}require(refused);
    }
    for(const auto& path:std::vector<std::string>{"",std::string(4097,'x')}){
        bool refused=false;try{unused.link_result(id,path);}catch(const a::ServiceError& e){refused=e.code=="invalid_request";}require(refused);
    }
    auto expired=unused.with_deadline(abstraction::ipc::Clock::now()-std::chrono::seconds(1));
    try{expired.link_result(id,destination);throw std::runtime_error("expired result link sent");}
    catch(const abstraction::ipc::FrameError& e){require(e.status==abstraction::ipc::Status::Timeout);}
    abstraction::ipc::CancellationSource cancelled;cancelled.cancel();
    try{unused.with_cancellation(cancelled.token()).link_result(id,destination);throw std::runtime_error("cancelled result link sent");}
    catch(const abstraction::ipc::FrameError& e){require(e.status==abstraction::ipc::Status::Cancelled);}
    std::cout<<"job result link checks passed\n";
}
struct CopyFixture : OperationsFixture {
    unsigned calls=0;
    std::string mode;
    f::job_api::ResultRead read_result(const f::job_api::RequestIdentity& id,const std::int64_t& offset,const std::int64_t& max) override {
        ++calls;require(max==65536);
        f::job_api::ResultRead r;r.outcome=abstraction::job::acceptance::ResultOutcome::Data;f::job_api::ResultChunk c;
        c.receipt.identity=id;c.receipt.logical_owner="owner";c.receipt.operation_id="op";
        c.receipt.history_retention_ms=1000;c.offset=offset;c.total=65537;
        c.data.assign(offset?1:65536,offset?2:1);c.eof=offset!=0;
        if(mode=="total"&&offset){++c.total;c.eof=false;}
        if(mode=="operation"&&offset)c.receipt.operation_id="changed";
        if(mode=="empty"){c.data.clear();c.total=0;c.eof=true;}
        if(mode=="not_ready"){r.outcome=abstraction::job::acceptance::ResultOutcome::NotReady;return r;}
        r.chunk=c;return r;
    }
};
class CopyBuffer : public std::stringbuf {
public:
    std::string mode;
    std::streamsize xsputn(const char* s,std::streamsize n) override {
        if(mode=="short")return std::stringbuf::xsputn(s,7);
        if(mode=="throw"){std::stringbuf::xsputn(s,7);throw std::runtime_error("sink failed after unknown prefix");}
        return std::stringbuf::xsputn(s,n);
    }
};
void job_copy() {
    namespace a=f::job_api;
    for(const std::string mode:{"normal","total","operation","empty","not_ready","short","throw"}){
        CopyFixture fixture;fixture.mode=mode;a::OperationControlDispatcher dispatch(fixture);
        const unsigned exchanges=(mode=="normal"||mode=="total"||mode=="operation")?2:1;
        SingleFrame pipe([&](const std::string& frame){return dispatch.exchange_frame(frame);},exchanges);
        f::JobsClient client(pipe.endpoint,5000,{},"owner");CopyBuffer buffer;buffer.mode=mode;std::ostream output(&buffer);
        auto copied=client.copy_result({"key","epoch"},output);pipe.finish();require(fixture.calls==exchanges);
        if(mode=="normal"){require(!copied.error&&copied.confirmed==65537&&buffer.str().size()==65537&&buffer.str().back()==2);}
        else if(mode=="empty"){require(!copied.error&&copied.confirmed==0&&buffer.str().empty());}
        else {
            require(copied.error!=nullptr);
            if(mode=="total"||mode=="operation"||mode=="not_ready"){
                try{std::rethrow_exception(copied.error);}catch(const a::ServiceError&e){require(e.code==(mode=="not_ready"?mode:"invalid_result"));}
                require(copied.confirmed==(mode=="not_ready"?0:65536));
            } else if(mode=="short"){require(copied.confirmed==7&&buffer.str().size()==7);}
            else {require(copied.confirmed==0&&buffer.str().size()==7);}
        }
    }
}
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
struct JobFixture:f::job_api::RecoverableAcceptance {
 f::job_api::HistoryWindow get_history_window()override{f::job_api::HistoryWindow h;h.logical_owner="owner";h.history_epoch="epoch";h.minimum_retention_ms=60000;return h;}
 f::job_api::AcceptanceResult submit(const f::job_api::Submission& s)override{
   require(s.identity.key=="explicit-key"&&s.spec.size()>750000);
   require(f::resolution_detail::contains(s.required_guarantees,"required@1"));
   f::job_api::AcceptanceResult r;r.outcome=abstraction::job::acceptance::AcceptanceOutcome::Accepted;f::job_api::Receipt receipt;
   receipt.identity=s.identity;receipt.logical_owner="owner";receipt.operation_id="original-op";
   receipt.accepted_guarantees=s.required_guarantees;receipt.history_retention_ms=60000;r.receipt=receipt;return r;
 }
 f::job_api::AcceptanceResult reconcile(const f::job_api::RequestIdentity&)override{f::job_api::AcceptanceResult r;r.outcome=abstraction::job::acceptance::AcceptanceOutcome::Unknown;return r;}
 f::job_api::CancellationResult cancel_work(const f::job_api::RequestIdentity&)override{f::job_api::CancellationResult r;r.outcome=abstraction::job::acceptance::CancellationOutcome::Requested;return r;}
 f::job_api::SetAcceptance submit_set(const f::job_api::JobSet&)override{throw std::logic_error("unexpected submit_set in job fixture");}
 f::job_api::AcceptanceResult submit_with_extensions(const f::job_api::SubmissionWithExtensions&)override{throw std::logic_error("unexpected submit_with_extensions in job fixture");}
};
void weak_job_receipts() {
 for(bool reconcile:{false,true}) {
  SingleFrame selected([&](const std::string& frame){
   auto v=f::job_api::detail::service_payload(frame);f::job_api::AcceptanceResult result;result.outcome=abstraction::job::acceptance::AcceptanceOutcome::Accepted;
   f::job_api::Receipt r;r.identity.key="key";r.identity.history_epoch="epoch";r.logical_owner="owner";r.operation_id="op";r.history_retention_ms=60000;result.receipt=r;
   std::string raw;
   if(reconcile){f::job_api::detail::OARecoverableAcceptanceReconcileResult p;p.value=result;f::job_api::detail::enc_oa_recoverable_acceptance_reconcile_result(raw,p,1);}
   else {f::job_api::detail::OARecoverableAcceptanceSubmitResult p;p.value=result;f::job_api::detail::enc_oa_recoverable_acceptance_submit_result(raw,p,1);}
   return f::job_api::detail::service_reply(v,raw,nullptr);
  });
  ResolverFixture catalogue;catalogue.capability="abstraction.job";catalogue.contract="abstraction.job/acceptance@1";catalogue.endpoint=selected.endpoint;
  f::ResolverDispatcher dispatcher(catalogue);SingleFrame bootstrap([&](const std::string& frame){return dispatcher.exchange_frame(frame);});
  auto jobs=f::Machine(bootstrap.endpoint).resolve_job_acceptance({"required@1"},abstraction::facade::Scope::Local);
  bool rejected=false;
  try {if(reconcile){f::job_api::RequestIdentity id;id.key="key";id.history_epoch="epoch";jobs.reconcile(id);}
    else {f::job_api::Submission value;value.identity.key="key";value.identity.history_epoch="epoch";value.kind="test";jobs.submit(value);}}
  catch(const f::job_api::ServiceError&e){rejected=e.code=="invalid_acceptance";}
  bootstrap.finish();selected.finish();
  if(!rejected)throw std::runtime_error(reconcile?"Reconcile accepted weaker binding receipt":"Submit accepted weaker binding receipt");
 }
}
void job_owner_consistency() {
 for(bool recovered:{false,true}) {
  SingleFrame selected([&](const std::string& frame){
   auto v=f::job_api::detail::service_payload(frame);std::string raw;
   if(v.method=="GetHistoryWindow") {f::job_api::detail::OARecoverableAcceptanceGetHistoryWindowResult p;p.value.logical_owner="original-owner";p.value.history_epoch="epoch";p.value.minimum_retention_ms=60000;f::job_api::detail::enc_oa_recoverable_acceptance_get_history_window_result(raw,p,1);}
   else {f::job_api::detail::OARecoverableAcceptanceReconcileResult p;p.value.outcome=abstraction::job::acceptance::AcceptanceOutcome::Accepted;f::job_api::Receipt r;r.identity.key="key";r.identity.history_epoch="epoch";r.logical_owner="different-owner";r.operation_id="op";r.history_retention_ms=60000;p.value.receipt=r;f::job_api::detail::enc_oa_recoverable_acceptance_reconcile_result(raw,p,1);}
   return f::job_api::detail::service_reply(v,raw,nullptr);
  },recovered?1:2);
  f::JobsClient jobs(selected.endpoint,5000,{},recovered?"original-owner":"");
  auto copied=jobs;
  if(!recovered)jobs.get_history_window();
  bool rejected=false;f::job_api::RequestIdentity id;id.key="key";id.history_epoch="epoch";
  try{copied.reconcile(id);}catch(const f::job_api::ServiceError&e){rejected=e.code=="invalid_acceptance";}
  selected.finish();if(!rejected)throw std::runtime_error("accepted changed logical owner");
 }
}
void job_binding() {
 static_assert(f::JobsClient::kMaxFrameBytes==2097152,"job provider frame budget changed");
 JobFixture provider;f::job_api::RecoverableAcceptanceDispatcher dispatcher(provider);
 SingleFrame selected([&](const std::string& frame){require(frame.size()>1048576);return dispatcher.exchange_frame(frame);});
 ResolverFixture catalogue;catalogue.capability="abstraction.job";catalogue.contract="abstraction.job/acceptance@1";catalogue.endpoint=selected.endpoint;
 f::ResolverDispatcher resolver(catalogue);
 SingleFrame bootstrap([&](const std::string& frame){return resolver.exchange_frame(frame);});
 auto client=f::Machine(bootstrap.endpoint).resolve_job_acceptance({"required@1"},abstraction::facade::Scope::Local);
 f::job_api::Submission submission;submission.identity.key="explicit-key";submission.identity.history_epoch="epoch";
 submission.kind="download";submission.spec.assign(800000,'x');submission.required_guarantees={};
 auto result=client.submit(submission);require(result.receipt&&result.receipt->operation_id=="original-op");require(submission.required_guarantees.empty());
 bootstrap.finish();selected.finish();
 // The resolved binding exposes the endpoint a caller persists for restart recovery.
 require(client.endpoint()==selected.endpoint);
 require(client.with_deadline(abstraction::ipc::Clock::now()+std::chrono::seconds(1)).endpoint()==selected.endpoint);
 require(f::JobsClient(client.endpoint(),5000,{"required@1"},"owner").endpoint()==selected.endpoint);
 {
  const std::string absent=R"(\\.\pipe\oa-absent-jobs-)"+std::to_string(GetCurrentProcessId());
  bool named=false;
  try{f::JobsClient(absent,1000).get_history_window();}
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
        if(cap=="logging")(defaults?machine.resolve_logging_sink():machine.resolve_logging_sink({"required@1"},abstraction::facade::Scope::Local)).write(binding_test::record_of(1,"selected logging"));
        if(cap=="config")require((defaults?machine.resolve_config_reader():machine.resolve_config_reader({"required@1"},abstraction::facade::Scope::Local)).read({}).stamp=="selected-config");
        if(cap=="router")require((defaults?machine.resolve_router():machine.resolve_router({"required@1"},abstraction::facade::Scope::Local)).hosts().doubled==std::vector<std::string>{"selected-router"});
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
void job_call_budget() {
    using namespace std::chrono_literals;
    struct Admission : f::job_api::RecoverableAcceptance {
        unsigned submits=0,reconciles=0,cancellations=0;
        f::job_api::AcceptanceResult accepted;
        f::job_api::HistoryWindow get_history_window()override {
            f::job_api::HistoryWindow h;h.logical_owner="fixed-owner";h.history_epoch="epoch";h.minimum_retention_ms=60000;return h;
        }
        f::job_api::AcceptanceResult submit(const f::job_api::Submission& s)override {
            ++submits;require(submits==1&&s.identity.key=="caller-key"&&s.identity.history_epoch=="epoch");
            require(s.required_guarantees==std::vector<std::string>{"required@1"});
            accepted.outcome=abstraction::job::acceptance::AcceptanceOutcome::Accepted;f::job_api::Receipt r;r.identity=s.identity;r.logical_owner="fixed-owner";
            r.operation_id="only-operation";r.accepted_guarantees=s.required_guarantees;r.history_retention_ms=60000;
            accepted.receipt=r;return accepted;
        }
        f::job_api::AcceptanceResult reconcile(const f::job_api::RequestIdentity& id)override {
            ++reconciles;require(id.key==accepted.receipt->identity.key&&id.history_epoch==accepted.receipt->identity.history_epoch);
            auto result=accepted;
            if(reconciles==2)result.receipt->logical_owner="other-owner";
            if(reconciles==3)result.receipt->accepted_guarantees.clear();
            return result;
        }
        f::job_api::CancellationResult cancel_work(const f::job_api::RequestIdentity&)override {
            ++cancellations;throw std::runtime_error("waiting expiry must not cancel work");
        }
        f::job_api::SetAcceptance submit_set(const f::job_api::JobSet&)override {
            throw std::runtime_error("unexpected submit_set");
        }
        f::job_api::AcceptanceResult submit_with_extensions(const f::job_api::SubmissionWithExtensions&)override {
            throw std::runtime_error("unexpected submit_with_extensions");
        }
    } admission;
    f::job_api::RecoverableAcceptanceDispatcher dispatcher(admission);
    SingleFrame selected([&](const std::string& frame){
        const auto method=f::job_api::detail::service_payload(frame).method;
        auto reply=dispatcher.exchange_frame(frame); // Acceptance precedes delayed/lost reply.
        if(method=="Submit"){std::this_thread::sleep_for(500ms);return std::string{};}
        return reply;
    },5);
    ResolverFixture provider;provider.capability="abstraction.job";provider.contract="abstraction.job/acceptance@1";provider.endpoint=selected.endpoint;
    f::ResolverDispatcher resolver(provider);
    SingleFrame bootstrap([&](const std::string& frame){std::this_thread::sleep_for(500ms);return resolver.exchange_frame(frame);});
    auto jobs=f::Machine(bootstrap.endpoint).resolve_job_acceptance({"required@1"},abstraction::facade::Scope::Local,abstraction::ipc::Clock::now()+800ms);
    auto history=jobs.get_history_window();
    f::job_api::Submission submission;submission.identity.key="caller-key";submission.identity.history_epoch=history.history_epoch;submission.kind="test";
    timeout([&]{jobs.submit(submission);});
    require(submission.required_guarantees.empty());
    auto recovery=jobs.with_deadline(abstraction::ipc::Clock::now()+2s);
    const auto result=recovery.reconcile(submission.identity);
    require(result.outcome=="accepted"&&result.receipt->operation_id=="only-operation"&&result.receipt->logical_owner==history.logical_owner);
    timeout([&]{jobs.reconcile(submission.identity);}); // Original scope stays expired.
    for(unsigned i=0;i<2;++i) {
        bool refused=false;
        try{recovery.with_deadline(abstraction::ipc::Clock::now()+2s).reconcile(submission.identity);}
        catch(const f::job_api::ServiceError&e){refused=e.code=="invalid_acceptance";}
        require(refused);
    }
    bootstrap.finish();selected.finish();
    require(admission.submits==1&&admission.reconciles==3&&admission.cancellations==0);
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
                if(cap=="logging")machine.resolve_logging_sink({"required@1"},abstraction::facade::Scope::Local,deadline).write(binding_test::record_of(1,"budget"));
                else if(cap=="router")require(machine.resolve_router({"required@1"},abstraction::facade::Scope::Local,deadline).hosts().doubled==std::vector<std::string>{"budget-router"});
                else require(machine.resolve_config_reader({"required@1"},abstraction::facade::Scope::Local,deadline).read({}).stamp=="budget-config");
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
        if(cap=="logging"){auto logger=machine.resolve_logging_sink({"required@1"},abstraction::facade::Scope::Local);logger.write(binding_test::record_of(1,"one"));logger.write(binding_test::record_of(1,"two"));}
        else if(cap=="router"){auto router=machine.resolve_router({"required@1"},abstraction::facade::Scope::Local);require(router.hosts().doubled==std::vector<std::string>{"budget-router"});require(router.hosts().doubled==std::vector<std::string>{"budget-router"});}
        else {auto config=machine.resolve_config_reader({"required@1"},abstraction::facade::Scope::Local);require(config.read({}).stamp=="reusable");require(config.read({}).stamp=="reusable");}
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
   auto jobs=f::Machine(argv[2]).resolve_job_acceptance({"abstraction.job/reconciliation@1"});
   auto history=jobs.get_history_window();
   f::job_api::Submission submission;submission.identity.key=argv[4];submission.identity.history_epoch=history.history_epoch;
   submission.kind="download";const std::string spec=R"({"source":"test"})";
   submission.spec.assign(spec.begin(),spec.end());submission.required_guarantees={"abstraction.job/reconciliation@1"};
   const auto accepted=jobs.submit(submission);require(accepted.outcome=="accepted"&&accepted.receipt&&accepted.receipt->logical_owner==history.logical_owner);
   const auto recovered=jobs.reconcile(submission.identity);require(recovered.outcome=="accepted"&&recovered.receipt);
   require(recovered.receipt->operation_id==accepted.receipt->operation_id&&recovered.receipt->logical_owner==accepted.receipt->logical_owner);
   require(recovered.receipt->accepted_guarantees==accepted.receipt->accepted_guarantees);
   std::cout<<f::job_api::encode(recovered);return 0;
 }
 if(argc==3&&std::string(argv[1])=="--observe") {
   auto result=f::Machine(argv[2]).observe();
   std::string raw;f::detail::enc_runtime_observation(raw,result.observation,0);std::cout<<raw<<"\n";
   if(result.error)std::rethrow_exception(result.error);
   return 0;
 }
 if(argc==3&&std::string(argv[1])=="--runtime") {
   f::Machine machine(argv[2]);
   machine.resolve_logging_sink().write(binding_test::record_of(1,"cpp-resolved-log"));
   machine.resolve_config_reader().read({});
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
 job_copy();
 job_operations();
 job_follow_budget();
 job_inventory_observations();
 job_links();
 job_binding();
 weak_job_receipts();
 job_owner_consistency();
 job_call_budget();
#endif
 std::cout<<"resolution binding checks passed\n";return 0;}catch(const std::exception&e){std::cerr<<e.what()<<'\n';return 1;}}
