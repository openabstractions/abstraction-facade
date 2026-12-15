#include <abstraction/ipc/client.h>
#include <stdexcept>
// opens counts every native open and framed call. The defines precede every OA
// header that reaches abstraction/ipc/frame.hpp, so the inline clients use them.
static unsigned opens;
static oa_ipc_status tracked_open(const char* path, size_t size, uint32_t timeout, oa_ipc_connection** connection) {
    ++opens;
    return oa_ipc_open(path,size,timeout,connection);
}
static oa_ipc_status tracked_call(const char* endpoint, size_t length, uint32_t timeout, oa_ipc_cancellation* token,
        const oa_ipc_server_expectation* server, const void* frame, size_t frame_length, uint32_t limit,
        uint32_t flags, oa_ipc_reply** reply, size_t* sent) {
    ++opens;
    return oa_ipc_session_call(endpoint,length,timeout,token,server,frame,frame_length,limit,flags,reply,sent);
}
static oa_ipc_status tracked_timed_call(const char*, size_t, uint32_t, oa_ipc_cancellation*,
        const oa_ipc_server_expectation*, const void*, size_t, uint32_t, uint32_t,
        oa_ipc_retime_fn, void*, oa_ipc_reply**, size_t*) {
    ++opens;
    return OA_IPC_INTERNAL_ERROR;
}
#ifndef ABSTRACTION_IPC_DETAIL_LINK_TIMED
#define ABSTRACTION_IPC_DETAIL_LINK_TIMED
#endif
#define oa_ipc_open tracked_open
#define oa_ipc_session_call tracked_call
#define oa_ipc_session_call_timed tracked_timed_call
#include <abstraction/facade/client.hpp>
#include "log_record.hpp"
#undef oa_ipc_open
#undef oa_ipc_session_call
#undef oa_ipc_session_call_timed

template<class Fn> void expired(Fn fn) {
    try { fn(); } catch(const abstraction::ipc::FrameError& e) {
        if(e.status==abstraction::ipc::Status::Timeout && opens==0)return;
        throw std::runtime_error("expired budget opened transport or lost timeout type");
    }
    throw std::runtime_error("expired budget was accepted");
}
int main() {
    const auto deadline=abstraction::ipc::Clock::now()-std::chrono::seconds(1);
    abstraction::facade::Machine machine("missing-endpoint");
    expired([&]{machine.resolve_logging_sink({},abstraction::facade::Scope::Any,deadline);});
    expired([&]{machine.resolve_config_reader({},abstraction::facade::Scope::Any,deadline);});
    abstraction::ipc::FrameTransport logTransport("missing-endpoint",deadline,abstraction::ipc::kDefaultMaxFrame);
    abstraction::logging::SinkClient<abstraction::ipc::FrameTransport> log(logTransport);
    expired([&]{log.write(binding_test::record_of(1,"must not send"));});
    abstraction::ipc::FrameTransport configTransport("missing-endpoint",deadline);
    abstraction::config::ConfigReaderClient<abstraction::ipc::FrameTransport> config(configTransport);
    expired([&]{config.read({});});
    expired([&]{machine.resolve_router({},abstraction::facade::Scope::Any,deadline);});
    abstraction::ipc::FrameTransport routerTransport("missing-endpoint",deadline,abstraction::ipc::kDefaultMaxFrame);
    abstraction::router::RouterClient<abstraction::ipc::FrameTransport> routerCopy(routerTransport);
    expired([&]{routerCopy.models(false);});
    expired([&]{routerCopy.hosts(false);});
    expired([&]{routerCopy.pick({});});
    expired([&]{machine.resolve_job_acceptance({},abstraction::facade::Scope::Any,deadline);});
    abstraction::ipc::FrameTransport jobTransport("missing-endpoint",deadline,abstraction::ipc::kClientMaxFrame);
    abstraction::job::acceptance::RecoverableAcceptanceClient<abstraction::ipc::FrameTransport> jobs(jobTransport);
    abstraction::job::acceptance::Submission submission;
    submission.identity.key="key";submission.identity.history_epoch="epoch";submission.kind="test";
    expired([&]{jobs.get_history_window();});
    expired([&]{jobs.submit(submission);});
    expired([&]{jobs.reconcile(submission.identity);});
    expired([&]{jobs.cancel_work(submission.identity);});
    abstraction::ipc::FrameTransport frame("missing-endpoint",deadline);
    expired([&]{frame.exchange_frame("{}");});
    expired([&]{frame.write_frame("{}");});
}
