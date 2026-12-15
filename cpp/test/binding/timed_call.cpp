#include <abstraction/ipc/client.h>
#include <string_view>

#ifdef OA_TEST_TIMED_ABI

#ifndef OA_TEST_NO_FEATURE_QUERY
extern "C" uint32_t oa_ipc_features() {
#ifdef OA_TEST_TIMED_FEATURE
    return OA_IPC_FEATURE_TIMED_CALL;
#else
    return 0;
#endif
}
#endif

extern "C" oa_ipc_status oa_ipc_session_call(const char*, size_t, uint32_t,
        oa_ipc_cancellation*, const oa_ipc_server_expectation*, const void* frame,
        size_t length, uint32_t, uint32_t flags, oa_ipc_reply** reply, size_t* sent) {
    *reply = nullptr;
    *sent = 0;
    const std::string_view original(static_cast<const char*>(frame), length);
    return !flags && original.find("\"method\": \"Describe\"") != original.npos &&
            original.find("\"timeout_ms\"") == original.npos
        ? OA_IPC_CANCELLED : OA_IPC_INTERNAL_ERROR;
}

extern "C" const unsigned char* oa_ipc_reply_data(const oa_ipc_reply*, size_t*) { return nullptr; }
extern "C" void oa_ipc_reply_release(oa_ipc_reply*) {}

#ifdef OA_TEST_TIMED_SYMBOL
extern "C" oa_ipc_status oa_ipc_session_call_timed(const char*, size_t, uint32_t,
        oa_ipc_cancellation*, const oa_ipc_server_expectation*, const void* frame,
        size_t length, uint32_t limit, uint32_t flags, oa_ipc_retime_fn retime,
        void* context, oa_ipc_reply** reply, size_t* sent) {
    *reply = nullptr;
    *sent = 0;
    const std::string_view original(static_cast<const char*>(frame), length);
    if (flags || !retime || original.find("\"timeout_ms\"") != original.npos)
        return OA_IPC_INTERNAL_ERROR;
    const void* first = nullptr;
    const void* second = nullptr;
    const void* third = nullptr;
    size_t first_length = 0;
    size_t second_length = 0;
    size_t third_length = 0;
    if (retime(context, 41, &first, &first_length) != OA_IPC_OK ||
            retime(context, 29, &second, &second_length) != OA_IPC_OK ||
            retime(context, 17, &third, &third_length) != OA_IPC_OK || !first || !second || !third)
        return OA_IPC_INTERNAL_ERROR;
    const std::string_view written(static_cast<const char*>(first), first_length);
    const std::string_view repeated(static_cast<const char*>(second), second_length);
    const std::string_view final(static_cast<const char*>(third), third_length);
    if (length == limit)
        return written == original && repeated == original && final == original ? OA_IPC_DISCONNECTED : OA_IPC_INTERNAL_ERROR;
    return written.find("\"timeout_ms\": 41") != written.npos &&
            repeated.find("\"timeout_ms\": 29") != repeated.npos &&
            final.find("\"timeout_ms\": 17") != final.npos
        ? OA_IPC_TIMEOUT : OA_IPC_INTERNAL_ERROR;
}
#endif

#else

#include <abstraction/ipc/frame.hpp>
#include <abstraction/facade/rec.h>

int main(int argc, char** argv) {
    if (argc != 2) return 1;
    const std::string_view mode(argv[1]);
    namespace facade = abstraction::facade;
    namespace ipc = abstraction::ipc;
    uint32_t limit = ipc::kDefaultMaxFrame;
    auto expected = ipc::Status::Cancelled;
    if (mode == "timed" || mode == "new_static") expected = ipc::Status::Timeout;
    if (mode == "bounded") {
        facade::detail::OAEndpointDescribeArguments arguments;
        facade::detail::OAServiceFrame request;
        request.version = 1;
        request.service = facade::kEndpointContract;
        request.method = "Describe";
        facade::detail::enc_oa_endpoint_describe_arguments(request.arguments, arguments, 1);
        std::string original;
        facade::detail::enc_oa_service_frame(original, request, 0);
        limit = static_cast<uint32_t>(original.size());
        expected = ipc::Status::Disconnected;
    }
    if (mode == "no_query") {
        for (const auto* endpoint : {"q134-fixture", "xpc:q134-fixture"}) {
            // A single exchange needs the feature query; channels are the
            // default since 5f07b75e49 and need none.
            auto forced = ipc::FrameTransport(endpoint).with_sessions(false);
            facade::EndpointClient client(forced);
            try {
                (void)client.describe();
                return 4;
            } catch (const ipc::FrameError& error) {
                if (error.status != ipc::Status::ProofUnavailable) return 5;
            }
        }
    }
    auto transport = ipc::FrameTransport("q134-fixture", 1000, limit).with_sessions();
    try {
        facade::EndpointClient client(transport);
        (void)client.describe();
    } catch (const ipc::FrameError& error) {
        return error.status == expected ? 0 : 2;
    }
    return 3;
}

#endif
