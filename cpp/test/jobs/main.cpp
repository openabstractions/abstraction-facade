#include <abstraction/facade/client.hpp>
#include <type_traits>
#include <iostream>
#include <sstream>
#include <thread>
#include <vector>
#ifdef OA_DOWNLOAD_REQUEST
#include <abstraction/download/request/rec.h>
#endif
int main(int argc,char**argv){
 try{
 namespace f=abstraction::facade;
 static_assert(std::is_base_of_v<f::job_api::RecoverableAcceptance,f::JobsClient>);
 static_assert(f::JobsClient::kMaxFrameBytes==2097152);
 if(argc==2&&std::string(argv[1])=="--default-runtime-endpoint") {std::cout<<abstraction::facade::runtime_endpoint()<<"\n";return 0;}
 if(argc==5&&std::string(argv[1])=="--runtime"&&std::string(argv[3])=="--jobs") {
   auto jobs=f::resolve_job_acceptance(f::ResolutionClient(argv[2]),{"abstraction.job/reconciliation@1"});
   auto history=jobs.get_history_window();
   f::job_api::Submission submission;submission.identity.key=argv[4];submission.identity.history_epoch=history.history_epoch;
   submission.kind="download";const std::string spec=R"({"source":"test"})";
   submission.spec.assign(spec.begin(),spec.end());submission.required_guarantees={"abstraction.job/reconciliation@1"};
   const auto accepted=jobs.submit(submission);
   if(accepted.outcome!="accepted"||!accepted.receipt||accepted.receipt->logical_owner!=history.logical_owner)return 5;
   const auto recovered=jobs.reconcile(submission.identity);
   if(recovered.outcome!="accepted"||!recovered.receipt||recovered.receipt->operation_id!=accepted.receipt->operation_id||
      recovered.receipt->logical_owner!=accepted.receipt->logical_owner||recovered.receipt->accepted_guarantees!=accepted.receipt->accepted_guarantees)return 6;
   std::cout<<f::job_api::encode(recovered);return 0;
 }
#ifdef OA_DOWNLOAD_REQUEST
 if(argc==5&&std::string(argv[1])=="--execute") {
   const auto deadline=abstraction::ipc::Clock::now()+std::chrono::seconds(15);
   auto jobs=f::resolve_job_operations(f::ResolutionClient(argv[2]),{"abstraction.job/reconciliation@1"},abstraction::facade::Scope::Local,deadline);
   const auto history=jobs.get_history_window();
   abstraction::download::request::Request request;
   const std::string url=argv[3];
   request.sources.push_back({url.rfind("https:",0)==0?"https":"http",url});
   const auto payload=abstraction::download::request::encode(request);
   f::job_api::Submission submission;submission.identity={argv[4],history.history_epoch};submission.kind="download";
   submission.spec.assign(payload.begin(),payload.end());
   const auto accepted=jobs.submit(submission);
   if(accepted.outcome!="accepted"||!accepted.receipt)throw std::runtime_error("request not accepted");
   for(;;) {
     auto observed=jobs.observe_work(submission.identity);
     if(observed.outcome!="observed"||!observed.snapshot)throw std::runtime_error("operation unobservable");
     const auto& snapshot=*observed.snapshot;
     if(snapshot.receipt.operation_id!=accepted.receipt->operation_id)throw std::runtime_error("operation changed");
     if(snapshot.state=="complete"){std::cout<<"PROGRESS "<<snapshot.progress.done<<" "<<snapshot.progress.total<<"\n";break;}
     if(snapshot.state=="failed"||snapshot.state=="cancelled")throw std::runtime_error("operation did not complete");
     if(abstraction::ipc::Clock::now()>=deadline)throw std::runtime_error("observation budget expired");
     std::this_thread::sleep_for(std::chrono::milliseconds(20));
   }
   std::ostringstream output;
   const auto copy=jobs.copy_result(submission.identity,output);
   if(copy.error)std::rethrow_exception(copy.error);
   const auto bytes=output.str();
   if(copy.confirmed!=static_cast<std::int64_t>(bytes.size()))throw std::runtime_error("copy count differs");
   static const char digits[]="0123456789abcdef";
   std::cout<<"RESULT ";for(unsigned char byte:bytes)std::cout<<digits[byte>>4]<<digits[byte&15];std::cout<<"\n";
   if(!std::cout)throw std::runtime_error("result output failed");
   return 0;
 }
#endif
 if(argc!=1)throw std::runtime_error("usage: facade_jobs_consumer [--default-runtime-endpoint | --runtime endpoint --jobs caller-key]");
 const auto expired=abstraction::ipc::Clock::now()-std::chrono::seconds(1);
 auto scoped=f::JobsClient("unused").with_deadline(expired);
 try{scoped.get_history_window();return 8;}catch(const abstraction::ipc::FrameError&e){if(e.status!=abstraction::ipc::Status::Timeout)return 9;}
 try{f::resolve_job_acceptance(f::ResolutionClient("unused"),{},abstraction::facade::Scope::Local,expired);return 10;}catch(const abstraction::ipc::FrameError&e){if(e.status!=abstraction::ipc::Status::Timeout)return 11;}
 f::JobsClient client("unused");
 try{client.reconcile({});return 1;}catch(const f::job_api::ServiceError&e){if(e.code!="invalid_submission")return 2;}
 f::ResolveRequest q;q.capability="abstraction.job";q.contracts={"abstraction.job/acceptance@1"};q.scope=abstraction::facade::Scope::Any;
 f::ResolveResult r;r.status=abstraction::facade::ResolutionStatus::Unavailable;
 try{f::local_binding(q,r);return 3;}catch(const f::ResolutionError&e){if(e.status!="unavailable")return 4;}
 // A provider that predates SubmitWithExtensions answers unknown_method: the
 // same submission goes once to Submit under the same identity. Any other
 // refusal propagates after one send (JOB-A20).
 {
   f::job_api::SubmissionWithExtensions request;
   request.submission.identity.key="k";request.submission.identity.history_epoch="e";request.submission.kind="download";
   request.extensions={{"abstraction.download/schedule@1",R"({"class":"interactive"})"}};
   std::vector<std::string> sent;std::vector<f::job_api::RequestIdentity> ids;
   const auto older=[&](const f::job_api::SubmissionWithExtensions&x)->f::job_api::AcceptanceResult{sent.push_back("SubmitWithExtensions");ids.push_back(x.submission.identity);throw f::job_api::ServiceError("unknown_method","older provider");};
   const auto plain=[&](const f::job_api::Submission&x){sent.push_back("Submit");ids.push_back(x.identity);f::job_api::AcceptanceResult a;a.outcome=f::job_api::AcceptanceOutcome::Unknown;return a;};
   if(f::job_detail::send_extended(request,older,plain).outcome!=f::job_api::AcceptanceOutcome::Unknown)return 12;
   if(sent!=std::vector<std::string>{"SubmitWithExtensions","Submit"}||ids[0].key!=ids[1].key||
      ids[0].history_epoch!=ids[1].history_epoch||ids[0].attempt!=ids[1].attempt)return 13;
   sent.clear();ids.clear();
   const auto forbidden=[&](const f::job_api::SubmissionWithExtensions&)->f::job_api::AcceptanceResult{sent.push_back("SubmitWithExtensions");throw f::job_api::ServiceError("forbidden","refused");};
   try{f::job_detail::send_extended(request,forbidden,plain);return 14;}catch(const f::job_api::ServiceError&e){if(e.code!="forbidden"||sent.size()!=1)return 15;}
 }
 return 0;
 }catch(const std::exception&e){std::cerr<<e.what()<<"\n";return 7;}
}
