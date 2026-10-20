#pragma once

#include <abstraction/facade/appmodel.h>
#include <memory>
#include <optional>
#include <string>
#include <string_view>

namespace abstraction::facade::appmodel {

struct McpFrame { uint64_t ticket = 0; std::string bytes; };

// The external MCP projection of one borrowed application-local core. The model
// outlives this session. The host owns frame I/O and the sole core event pump;
// no application callback or I/O executes inside these methods.
// Internal C++ owner; foreign hosts cross the C ABI in appmodel.h.
class McpSession {
public:
    McpSession(oa_appmodel* model, std::string name, std::string version = "0");
    ~McpSession();
    McpSession(const McpSession&) = delete;
    McpSession& operator=(const McpSession&) = delete;

    // One complete JSON-RPC message (without its transport newline).
    // True means this input owns a response lifecycle. Notifications, ignored
    // responses and admitted open listens return false. Tickets are host-only.
    bool receive(std::string_view frame, uint64_t host_ticket = 0);
    oa_appmodel_status activation(std::string_view application, std::string_view generated_verb,
                                 uint64_t callback, oa_appmodel_error* error = nullptr);
    std::string tool_kind(std::string_view name);
    // Feed events after oa_appmodel_next returns. True consumes this session's
    // correlated reply; notices are broadcast and return false. Host callback
    // events are always left to the host. canonical is the event's copied bytes.
    // For an owned event, host_ticket receives its originating host correlation;
    // otherwise it is zero. Callback routing never consumes the callback.
    bool accept(const oa_appmodel_event& event, std::string_view canonical, uint64_t* host_ticket = nullptr);
    // Empty bytes mark terminal host completion with no wire output.
    std::optional<McpFrame> next_output();
    // Compatibility byte pump skips internal silent completions.
    std::optional<std::string> next_frame();
    // EOF/transport retirement suppresses output. Core calls and issued host
    // callbacks keep their own lifetimes; this never closes the application.
    void retire();
private:
    struct Impl;
    std::unique_ptr<Impl> impl_;
};

} // namespace abstraction::facade::appmodel

extern "C" {
OA_APPMODEL_API oa_appmodel_status oa_appmodel_annotations(oa_appmodel_bytes command_class, int idempotent, oa_appmodel_buffer*);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_protocol_versions(oa_appmodel_buffer*);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_tool_classes(oa_appmodel_buffer*);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_tool_result(oa_appmodel_bytes record_kind, oa_appmodel_bytes canonical_record, oa_appmodel_buffer*);
}
