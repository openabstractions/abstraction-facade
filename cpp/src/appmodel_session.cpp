#include <abstraction/facade/appmodel_mcp.h>
#include "appmodel_lifetime.hpp"
#include <algorithm>
#include <mutex>
#include <stdexcept>

struct oa_appmodel_session {
    oa_appmodel* model;
    abstraction::facade::appmodel::McpSession session;
    std::mutex entry;
    std::optional<abstraction::facade::appmodel::McpFrame> frame;
    oa_appmodel_session(oa_appmodel* m, std::string name, std::string version)
        : model(m), session(m, std::move(name), std::move(version)) {}
};
namespace {
std::string input(oa_appmodel_bytes b, bool frame = true) {
    if ((!b.data && b.size) || (frame && b.size > 1048576)) throw std::invalid_argument("frame bound");
    return b.size ? std::string(b.data, b.size) : std::string();
}
template<class F> oa_appmodel_status entry(oa_appmodel_session* s, F f) {
    if (!s) return OA_APPMODEL_INVALID;
    try { std::lock_guard<std::mutex> lock(s->entry); return f(); }
    catch (...) { return OA_APPMODEL_INTERNAL; }
}
}
extern "C" {
oa_appmodel_status oa_appmodel_session_create(oa_appmodel* model, oa_appmodel_bytes name,
    oa_appmodel_bytes version, oa_appmodel_session** out) {
    if (!model || !out) return OA_APPMODEL_INVALID;
    *out = nullptr;
    try {
        auto s = std::make_unique<oa_appmodel_session>(model, input(name), input(version));
        abstraction::facade::appmodel::core::retain_session(model); *out = s.release(); return OA_APPMODEL_OK;
    } catch (...) { return OA_APPMODEL_INTERNAL; }
}
oa_appmodel_status oa_appmodel_session_receive(oa_appmodel_session* s, uint64_t ticket, oa_appmodel_bytes frame, int* responding) {
    return entry(s, [&] { if (!responding || !ticket) return OA_APPMODEL_INVALID;
        *responding = s->session.receive(input(frame), ticket) ? 1 : 0; return OA_APPMODEL_OK; });
}
oa_appmodel_status oa_appmodel_session_activation(oa_appmodel_session* s,oa_appmodel_bytes app,oa_appmodel_bytes verb,uint64_t callback,oa_appmodel_error* error) {
    return entry(s,[&]{return s->session.activation(input(app),input(verb),callback,error);});
}
oa_appmodel_status oa_appmodel_session_tool_kind(oa_appmodel_session* s,oa_appmodel_bytes name,oa_appmodel_buffer* out) {
    return entry(s,[&]{if(!out)return OA_APPMODEL_INVALID;auto kind=s->session.tool_kind(input(name));if(kind.empty())return OA_APPMODEL_NOT_FOUND;
        out->size=kind.size();if(out->capacity<out->size)return OA_APPMODEL_BUFFER;if(!out->data && out->size)return OA_APPMODEL_INVALID;
        std::copy(kind.begin(),kind.end(),out->data);return OA_APPMODEL_OK;});
}
oa_appmodel_status oa_appmodel_session_accept(oa_appmodel_session* s, const oa_appmodel_event* event,
    oa_appmodel_bytes canonical, int* consumed, uint64_t* ticket) {
    return entry(s, [&] { if (!event || !consumed || !ticket) return OA_APPMODEL_INVALID;
        // This span is an already-issued core record, not a transport frame.
        // Its record budget can include envelope overhead beyond the carrier.
        *consumed = s->session.accept(*event, input(canonical, false), ticket) ? 1 : 0; return OA_APPMODEL_OK; });
}
oa_appmodel_status oa_appmodel_session_next(oa_appmodel_session* s, uint64_t* ticket, oa_appmodel_buffer* out) {
    return entry(s, [&] {
        if (!out || !ticket) return OA_APPMODEL_INVALID;
        if (!s->frame) s->frame = s->session.next_output();
        if (!s->frame) return OA_APPMODEL_EMPTY;
        out->size = s->frame->bytes.size();
        if (out->capacity < out->size) return OA_APPMODEL_BUFFER;
        if (!out->data && out->size) return OA_APPMODEL_INVALID;
        *ticket = s->frame->ticket;
        std::copy(s->frame->bytes.begin(), s->frame->bytes.end(), out->data); s->frame.reset(); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_session_retire(oa_appmodel_session* s) {
    return entry(s, [&] { s->session.retire(); s->frame.reset(); return OA_APPMODEL_OK; });
}
oa_appmodel_status oa_appmodel_session_destroy(oa_appmodel_session* s) {
    if (!s) return OA_APPMODEL_OK;
    try {
        { std::lock_guard<std::mutex> lock(s->entry); s->session.retire(); }
        abstraction::facade::appmodel::core::release_session(s->model); delete s; return OA_APPMODEL_OK;
    } catch (...) { return OA_APPMODEL_INTERNAL; }
}
oa_appmodel_status oa_appmodel_create_p(const oa_appmodel_bytes* instance,const oa_appmodel_bytes* bounds,const oa_appmodel_bytes* extensions,oa_appmodel** out,oa_appmodel_error* error) {
    if(!instance || !bounds || !extensions){if(out)*out=nullptr;return OA_APPMODEL_INVALID;}return oa_appmodel_create(*instance,*bounds,*extensions,out,error);
}
oa_appmodel_status oa_appmodel_session_activation_p(oa_appmodel_session* session,const oa_appmodel_bytes* application,const oa_appmodel_bytes* verb,uint64_t callback,oa_appmodel_error* error) {
    if(!application || !verb)return OA_APPMODEL_INVALID;return oa_appmodel_session_activation(session,*application,*verb,callback,error);
}
oa_appmodel_status oa_appmodel_complete_activation_p(oa_appmodel* model,uint64_t call,const oa_appmodel_bytes* result,oa_appmodel_error* error) {
    if(!result)return OA_APPMODEL_INVALID;return oa_appmodel_complete_activation(model,call,*result,error);
}
oa_appmodel_status oa_appmodel_session_create_p(oa_appmodel* model,const oa_appmodel_bytes* name,const oa_appmodel_bytes* version,oa_appmodel_session** out) {
    if(!name || !version){if(out)*out=nullptr;return OA_APPMODEL_INVALID;}return oa_appmodel_session_create(model,*name,*version,out);
}
oa_appmodel_status oa_appmodel_session_receive_p(oa_appmodel_session* session,uint64_t ticket,const oa_appmodel_bytes* frame,int* responding) {
    if(!frame)return OA_APPMODEL_INVALID;return oa_appmodel_session_receive(session,ticket,*frame,responding);
}
oa_appmodel_status oa_appmodel_session_accept_p(oa_appmodel_session* session,const oa_appmodel_event* event,const oa_appmodel_bytes* canonical,int* consumed,uint64_t* ticket) {
    if(!canonical)return OA_APPMODEL_INVALID;return oa_appmodel_session_accept(session,event,*canonical,consumed,ticket);
}
}
