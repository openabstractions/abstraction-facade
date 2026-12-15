#include <abstraction/facade/client.hpp>
#include <abstraction/job/recipes/job_recipes.h>
#include <iostream>
#include <sstream>
#include <vector>
#ifdef OA_DOWNLOAD_REQUEST
#include <abstraction/download/request/rec.h>
#endif
int main(int argc,char**argv){
 try{
 namespace f=abstraction::facade;
 namespace jr=abstraction::job::recipes;
 namespace ipc=abstraction::ipc;
 namespace job_api=abstraction::job::acceptance;
 if(argc==2&&std::string(argv[1])=="--default-runtime-endpoint") {std::cout<<abstraction::facade::runtime_endpoint()<<"\n";return 0;}
 if(argc==5&&std::string(argv[1])=="--runtime"&&std::string(argv[3])=="--jobs") {
   auto jobs=f::resolve_job_acceptance(f::ResolutionClient(argv[2]),{"abstraction.job/reconciliation@1"});
   auto history=jobs->get_history_window();
   auto& transport=jobs.transport();
   jr::SubmitInput in;in.guarantees={"abstraction.job/reconciliation@1"};in.owner=history.logical_owner;
   in.submission.identity.key=argv[4];in.submission.identity.history_epoch=history.history_epoch;
   in.submission.kind="download";const std::string spec=R"({"source":"test"})";
   in.submission.spec.assign(spec.begin(),spec.end());
   const auto accepted=jr::submit(transport,in);
   if(!accepted.receipt||accepted.owner!=history.logical_owner)return 5;
   const auto recovered=jr::reconcile(transport,{in.submission.identity,accepted.owner}).result;
   if(recovered.outcome!="accepted"||!recovered.receipt||recovered.receipt->operation_id!=accepted.receipt->operation_id||
      recovered.receipt->logical_owner!=accepted.receipt->logical_owner||recovered.receipt->accepted_guarantees!=accepted.receipt->accepted_guarantees)return 6;
   std::cout<<job_api::encode(recovered);return 0;
 }
#ifdef OA_DOWNLOAD_REQUEST
 if(argc==5&&std::string(argv[1])=="--execute") {
   const auto deadline=ipc::Clock::now()+std::chrono::seconds(15);
   auto jobs=f::resolve_job_operations(f::ResolutionClient(argv[2]),{"abstraction.job/reconciliation@1"},abstraction::facade::Scope::Local,deadline);
   auto& transport=jobs.transport();
   const auto history=job_api::RecoverableAcceptanceClient<ipc::FrameTransport>(transport).get_history_window();
   abstraction::download::request::Request request;
   const std::string url=argv[3];
   request.sources.push_back({url.rfind("https:",0)==0?"https":"http",url});
   const auto payload=abstraction::download::request::encode(request);
   jr::SubmitInput in;in.guarantees={"abstraction.job/reconciliation@1"};in.owner=history.logical_owner;
   in.submission.identity={argv[4],history.history_epoch};in.submission.kind="download";
   in.submission.spec.assign(payload.begin(),payload.end());
   const auto accepted=jr::submit(transport,in);
   if(!accepted.receipt)throw std::runtime_error("request not accepted");
   std::optional<job_api::OperationSnapshot> last;
   for(const auto& snapshot:jr::follow(transport,{in.submission.identity,accepted.owner})) {
     if(snapshot.receipt.operation_id!=accepted.receipt->operation_id)throw std::runtime_error("operation changed");
     last=snapshot;
   }
   if(!last||last->state!="complete")throw std::runtime_error("operation did not complete");
   std::cout<<"PROGRESS "<<last->progress.done<<" "<<last->progress.total<<"\n";
   std::string bytes;
   jr::CopyResultInput copy;copy.identity=in.submission.identity;copy.owner=accepted.owner;copy.parallel=16;
   copy.destination=[&](const std::uint8_t* data,std::size_t n){bytes.append(reinterpret_cast<const char*>(data),n);};
   const auto written=jr::copy_result(transport,copy).written;
   if(written!=static_cast<std::int64_t>(bytes.size()))throw std::runtime_error("copy count differs");
   static const char digits[]="0123456789abcdef";
   std::cout<<"RESULT ";for(unsigned char byte:bytes)std::cout<<digits[byte>>4]<<digits[byte&15];std::cout<<"\n";
   if(!std::cout)throw std::runtime_error("result output failed");
   return 0;
 }
#endif
 if(argc!=1)throw std::runtime_error("usage: facade_jobs_consumer [--default-runtime-endpoint | --runtime endpoint --jobs caller-key]");
 const auto expired=ipc::Clock::now()-std::chrono::seconds(1);
 {
   auto scoped=ipc::FrameTransport("unused",expired,ipc::kClientMaxFrame);
   try{job_api::RecoverableAcceptanceClient<ipc::FrameTransport>(scoped).get_history_window();return 8;}catch(const ipc::FrameError&e){if(e.status!=ipc::Status::Timeout)return 9;}
 }
 try{f::resolve_job_acceptance(f::ResolutionClient("unused"),{},abstraction::facade::Scope::Local,expired);return 10;}catch(const ipc::FrameError&e){if(e.status!=ipc::Status::Timeout)return 11;}
 f::ResolveRequest q;q.capability="abstraction.job";q.contracts={"abstraction.job/acceptance@1"};q.scope=abstraction::facade::Scope::Any;
 f::ResolveResult r;r.status=abstraction::facade::ResolutionStatus::Unavailable;
 try{f::local_binding(q,r);return 3;}catch(const f::ResolutionError&e){if(e.status!="unavailable")return 4;}
 return 0;
 }catch(const std::exception&e){std::cerr<<e.what()<<"\n";return 7;}
}
