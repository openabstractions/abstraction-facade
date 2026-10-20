#include <abstraction/facade/appmodel_mcp.h>
#include <abstraction/facade/appmodel/rec.h>
#include <abstraction/facade/applications/rec.h>
#include <abstraction/facade/registration/rec.h>
#include "appmodel_json.hpp"
#include "appmodel_lifetime.hpp"
#include <algorithm>
#include <deque>
#include <map>
#include <mutex>
#include <set>
#include <stdexcept>

namespace abstraction::facade::appmodel {
namespace {
using Members = std::map<std::string, std::string>;
namespace native = abstraction::facade::applications;
namespace registration = abstraction::facade::registration;
struct SessionActivation { std::string application; registration::ActivationVerb verb; uint64_t callback; };
const std::vector<std::string> protocols = {"2026-07-28", "2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"};
const std::string protocol = "io.modelcontextprotocol/protocolVersion";
const std::string client_capabilities = "io.modelcontextprotocol/clientCapabilities";
const std::string server_info = "io.modelcontextprotocol/serverInfo";
const std::string subscription = "io.modelcontextprotocol/subscriptionId";
const std::string model_meta = "org.openabstractions/appmodel";
const std::string capabilities = R"({"tools":{"listChanged":true},"resources":{"subscribe":true,"listChanged":true}})";
std::string q(const std::string& text) { return core::quote(text); }
std::string compact(std::string_view raw) {
    std::string out; bool quoted = false, escape = false;
    for (unsigned char c : raw) {
        if (quoted) { out += static_cast<char>(c); if (escape) escape = false; else if (c == '\\') escape = true; else if (c == '"') quoted = false; }
        else if (c == '"') { quoted = true; out += '"'; }
        else if (!detail::ws(c)) out += static_cast<char>(c);
    }
    return out;
}
std::string tool_result(const std::string& raw) {
    auto record=core::Json::parse(raw);auto outcome=record.member_text("outcome");
    bool ok=outcome=="applied"||outcome=="proposed"||outcome=="accepted"||outcome=="page";
    return "{\"content\":[{\"type\":\"text\",\"text\":"+q(raw)+"}],\"structuredContent\":"+compact(raw)+",\"isError\":"+(ok?"false":"true")+'}';
}
struct RpcError { int code; std::string text, id = "null", data; };

// MCP owns envelope shape. The generated reader supplies lexical JSON/UTF-8
// primitives; duplicate members inside an OA arguments span are left untouched
// for the core's generated record reader (FAC-M29).
void span_string(detail::Reader& r) {
    if (r.at() != '"') r.refuse("malformed"); ++r.pos;
    while (r.pos < r.buf.size()) { auto c = r.at(); ++r.pos; if (c == '"') return; if (c < 0x20) r.refuse("malformed"); if (c == '\\') { if (r.pos == r.buf.size()) r.refuse("malformed"); ++r.pos; } }
    r.refuse("malformed");
}
void span_key(detail::Reader& r) { span_string(r); r.skip_ws(); if (r.at() != ':') r.refuse("malformed"); ++r.pos; }
size_t span_value(detail::Reader& r) {
    // Delimiter walk only: an OA span's escape/surrogate, duplicate-key and
    // depth refusals must come from its generated core record reader. This is
    // iterative, as in the former MCP owner, including deeply nested arguments.
    std::vector<unsigned char> stack; size_t deepest = 0;
    for (;;) {
        r.skip_ws(); auto c = r.at();
        if (c == '{' || c == '[') {
            stack.push_back(c == '{' ? '}' : ']'); deepest = std::max(deepest, stack.size()); ++r.pos; r.skip_ws();
            if (r.at() != stack.back()) { if (c == '{') span_key(r); continue; }
        } else if (c == '"') span_string(r); else r.skip_value();
        while (!stack.empty()) {
            r.skip_ws(); c = r.at();
            if (c == stack.back()) { stack.pop_back(); ++r.pos; continue; }
            if (c != ',') r.refuse("malformed"); ++r.pos; r.skip_ws(); if (stack.back() == '}') span_key(r); break;
        }
        if (stack.empty()) return deepest;
    }
}
Members members(std::string_view raw, int code = -32600, const std::string& id = "null", size_t nested = 1) {
    detail::Reader r{raw}; r.limit = 1000; r.skip_ws();
    if (r.at() != '{') throw RpcError{code, "Invalid Request", id};
    Members out; ++r.pos; r.skip_ws();
    if (r.at() != '}') for (;;) {
        r.skip_ws(); auto key = r.str(); r.skip_ws(); if (r.at() != ':') r.refuse("malformed"); ++r.pos; r.skip_ws();
        auto start = r.pos; auto depth = span_value(r);
        if (key != "params" && key != "arguments" && depth + nested > 1000) throw RpcError{-32700, "nesting deeper than 1000", id};
        if (!out.emplace(key, std::string(raw.substr(start, r.pos - start))).second) throw RpcError{code, "Invalid Request: repeated member", id};
        r.skip_ws(); if (r.at() != ',') break; ++r.pos;
    }
    if (r.at() != '}') r.refuse("malformed"); ++r.pos; r.skip_ws(); if (r.pos != raw.size()) r.refuse("trailing_bytes"); return out;
}
std::string string_value(const Members& values, const std::string& key, const std::string& id, int code = -32602, bool required = false) {
    auto p = values.find(key);
    if (p == values.end()) { if (required) throw RpcError{code, "Invalid params: " + key, id}; return {}; }
    detail::Reader r{p->second}; r.skip_ws(); if (r.at() != '"') throw RpcError{code, "Invalid params: " + key, id}; return r.str();
}
std::string value_or(const Members& values, const std::string& key, const std::string& fallback) { auto p = values.find(key); return p == values.end() ? fallback : p->second; }
std::string object(const Members& values) { std::string out = "{"; for (const auto& entry : values) { if (out.size()>1) out += ','; out += q(entry.first)+':'+entry.second; } return out+'}'; }
std::vector<std::string> string_items(std::string_view raw) {
    detail::Reader r{raw}; r.limit = 1000; r.skip_ws(); if (r.at() != '[') return {};
    std::vector<std::string> out; ++r.pos; r.skip_ws();
    if (r.at() != ']') for (;;) { r.skip_ws(); if (r.at() == '"') out.push_back(r.str()); else span_value(r); r.skip_ws(); if (r.at() != ',') break; ++r.pos; }
    if (r.at() != ']') r.refuse("malformed"); return out;
}

// Share the core's exact decimal owner; retain the original token for replies.
std::string request_key(std::string raw) {
    if (!raw.empty() && raw[0] == '"') { detail::Reader r{raw}; return "s:" + r.str(); }
    if (raw.empty() || !(raw[0] == '-' || (raw[0] >= '0' && raw[0] <= '9'))) throw RpcError{-32600, "Invalid Request: id"};
    detail::Reader r{raw}; r.skip_number(); if (r.pos != raw.size()) throw RpcError{-32600, "Invalid Request: id"};
    core::Decimal value(raw);
    if (!value.integer()) throw RpcError{-32600, "Invalid Request: id"};
    if (!value.sign) return "n:0";
    return "n:" + std::string(value.sign < 0 ? "-" : "") + value.digits + "e"
        + (value.order.negative ? "-" : "") + value.order.digits;
}
struct Message {
    Members top, params; std::string id = "null", key, method; bool response = false, has_id = false;
    explicit Message(std::string_view raw) {
        top = members(raw);
        if (string_value(top, "jsonrpc", "null", -32600, true) != "2.0") throw RpcError{-32600, "Invalid Request: jsonrpc"};
        response = !top.count("method") && (top.count("result") || top.count("error")); if (response) return;
        has_id = top.count("id") != 0;
        if (has_id) { id = top.at("id"); try { key = request_key(id); } catch (const RpcError&) { throw RpcError{-32600, "Invalid Request: id"}; } }
        method = string_value(top, "method", id, -32600, true);
        if (top.count("params")) params = members(top.at("params"), -32600, id, 2);
    }
};
std::string array(const std::vector<std::string>& values) { return core::joined(values); }
std::string quoted_array(const std::vector<std::string>& values) { std::vector<std::string> out; for (const auto& v : values) out.push_back(q(v)); return array(out); }
bool generation(const Message& message) {
    auto p = message.params.find("_meta"); if (p == message.params.end()) return false;
    auto meta = members(p->second, -32602, message.id); auto v = meta.find(protocol); if (v == meta.end() || v->second.empty() || v->second[0] != '"') return false;
    auto asked = string_value(meta, protocol, message.id);
    if (asked < protocols.front()) return false;
    if (asked != protocols.front()) throw RpcError{-32022, "Unsupported protocol version", message.id, "{\"supported\":" + quoted_array(protocols) + ",\"requested\":" + q(asked) + '}'};
    auto c = meta.find(client_capabilities); if (c == meta.end() || c->second.empty() || c->second[0] != '{') throw RpcError{-32602, "Invalid params: _meta " + client_capabilities, message.id};
    return true;
}
// The members of a request's _meta["org.openabstractions/appmodel"]: the
// gateway's extensions in initialize (FAC-M1, FAC-M11) and the person's mark
// on a tools/call (FAC-M9).
Members model_fields(const Message& message) {
    auto p = message.params.find("_meta"); if (p == message.params.end()) return {};
    auto meta = members(p->second, -32602, message.id); auto model = meta.find(model_meta);
    if (model == meta.end() || model->second.empty() || model->second[0] != '{') return {};
    return members(model->second, -32602, message.id);
}
bool lists_detail(const Message& message) {
    auto fields = model_fields(message); auto listed = fields.find("extensions"); if (listed == fields.end()) return false;
    auto words = string_items(listed->second); return std::find(words.begin(), words.end(), "detail") != words.end();
}
bool by_person(const Message& message) { auto fields = model_fields(message); auto p = fields.find("by_person"); return p != fields.end() && p->second == "true"; }
std::string percent_encode(const std::string& s) {
    static const char* hex = "0123456789ABCDEF"; std::string out;
    for (unsigned char c : s) if ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~') out += char(c); else { out += '%'; out += hex[c >> 4]; out += hex[c & 15]; }
    return out;
}
std::optional<std::string> percent_decode(const std::string& s) {
    auto digit = [](char c) { return c >= '0' && c <= '9' ? c - '0' : c >= 'a' && c <= 'f' ? c - 'a' + 10 : c >= 'A' && c <= 'F' ? c - 'A' + 10 : -1; };
    std::string out; for (size_t i = 0; i < s.size(); ++i) { if (s[i] != '%') out += s[i]; else { if (i + 2 >= s.size() || digit(s[i+1]) < 0 || digit(s[i+2]) < 0) return {}; out += char(digit(s[i+1]) * 16 + digit(s[i+2])); i += 2; } }
    return detail::valid_utf8(out) ? std::optional<std::string>(out) : std::nullopt;
}
std::string uri_of(const std::string& context) { return "appmodel://" + percent_encode(context); }
oa_appmodel_bytes bytes(const std::string& s) { return {s.data(), s.size()}; }
template<class F> std::string copied(F fn) {
    oa_appmodel_buffer out{}; oa_appmodel_error error{}; auto status = fn(&out, &error);
    if (status != OA_APPMODEL_BUFFER && status != OA_APPMODEL_OK) throw std::runtime_error("AppModel metadata unavailable");
    std::string raw(out.size, '\0'); out.data = raw.data(); out.capacity = raw.size(); status = fn(&out, &error);
    if (status != OA_APPMODEL_OK) throw std::runtime_error("AppModel metadata changed during copy"); raw.resize(out.size); return raw;
}
std::string hints(const std::string& cls, bool idempotent = false) {
    bool read = cls == "read" || cls == "reveal" || cls == "propose";
    return "{\"readOnlyHint\":" + std::string(read ? "true" : "false") + ",\"openWorldHint\":" + (cls == "spend" || cls == "send" ? "true" : "false") + ",\"idempotentHint\":" + (idempotent ? "true" : "false") + (read ? "" : std::string(",\"destructiveHint\":") + (cls == "destroy" ? "true" : "false")) + '}';
}
// External MCP input schemas project the existing binding vocabulary; core
// generated request decoders remain the validation owner.
const std::string string_schema = R"({"type":"string"})";
const std::string strings_schema = R"({"type":"array","items":{"type":"string"}})";
const std::string ref_schema = R"({"type":"object","required":["instance","context","epoch"],"properties":{"instance":{"type":"string"},"context":{"type":"string"},"epoch":{"type":"string"}}})";
std::map<std::string, std::string> binding_properties() {
    return {{"app_describe", "{}"}, {"app_contexts", "{}"},
        {"app_read", "{\"context\":" + ref_schema + ",\"entities\":" + strings_schema + R"(,"cursor":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":1024}})"},
        {"app_changes", "{\"context\":" + ref_schema + R"(,"after_revision":{"type":"string"},"wait_ms":{"type":"integer","minimum":0,"maximum":30000}})"},
        {"app_reveal", "{\"context\":" + ref_schema + ",\"entities\":" + strings_schema + R"(,"style":{"type":"string","enum":["highlight","scroll_to","frame"]}})"},
        {"app_undo", "{\"context\":" + ref_schema + R"(,"undo_group":{"type":"string"},"expected_revision":{"type":"string"},"idempotency_key":{"type":"string"}})"},
        {"app_job", R"({"instance":{"type":"string"},"job":{"type":"string"}})"}};
}
const std::map<std::string,std::string>& tool_classes() {
    static const auto classes=[](){std::map<std::string,std::string> result;for(const auto& name:kBindingTools)result.emplace(name,name=="app_undo"?"edit":name=="app_reveal"?"reveal":"read");return result;}();return classes;
}
std::string tool_list(const std::map<std::string, SessionActivation>& activations, const std::string& canonical) {
    auto description = decode_description_result(canonical); if (!description.description) throw std::runtime_error("AppModel description unavailable");
    const auto& d = *description.description; std::vector<std::string> tools;
    auto properties_by_name = binding_properties();
    for (const auto& name : kBindingTools) {
        const auto entry = std::make_pair(name, properties_by_name.at(name));
        if (entry.first == "app_undo" && std::find(d.extensions.begin(), d.extensions.end(), "undo") == d.extensions.end()) continue;
        auto properties = core::Json::parse(entry.second); std::vector<std::string> required; for (const auto& p : properties.object) required.push_back(q(p.first));
        const auto& cls=tool_classes().at(entry.first);
        tools.push_back("{\"name\":" + q(entry.first) + ",\"inputSchema\":{\"type\":\"object\",\"properties\":" + entry.second + ",\"required\":" + array(required) + "},\"annotations\":" + hints(cls) + '}');
    }
    for (const auto& c : d.commands) {
        auto properties = "{\"context\":" + ref_schema + ",\"arguments\":" + c.input_schema + R"(,"mode":{"type":"string","enum":["propose","apply"]},"expected_revision":{"type":"string"},"idempotency_key":{"type":"string"},"proposal":{"type":"string"}})";
        tools.push_back("{\"name\":" + q(c.name) + ",\"title\":" + q(c.title) + ",\"description\":" + q(c.description) + ",\"inputSchema\":{\"type\":\"object\",\"required\":[\"context\",\"arguments\",\"mode\",\"expected_revision\",\"idempotency_key\"],\"properties\":" + properties + "},\"annotations\":" + hints(std::string(wire_name(c.class_)), c.idempotent) + ",\"_meta\":{" + q(model_meta) + ":{\"class\":" + q(std::string(wire_name(c.class_))) + ",\"proposable\":" + (c.proposable ? "true" : "false") + ",\"undoable\":" + (c.undoable ? "true" : "false") + ",\"targets\":" + quoted_array(c.targets) + "}}}");
    }
    for (const auto& entry : activations) { const auto& v = entry.second.verb;
        tools.push_back("{\"name\":" + q(v.name) + ",\"inputSchema\":" + v.input_schema + ",\"annotations\":" + hints(std::string(wire_name(v.class_))) + '}'); }
    return "{\"tools\":" + array(tools) + '}';
}
} // namespace

struct McpSession::Impl {
    struct Request { std::string id, key, projection, uri; bool discovered = false, cancelled = false; uint64_t ticket = 0; };
    struct Listen { std::string id; bool tools = false, contexts = false; std::set<std::string> uris; };
    oa_appmodel* model; std::string info; std::mutex mutex; bool initialized = false, retired = false, detail = false;
    std::set<std::string> subscribed; std::map<std::string, Listen> listens;
    std::map<std::string, SessionActivation> activations;
    struct Output { McpFrame frame; bool terminal; };
    std::map<uint64_t, Request> pending; std::deque<Output> output;
    uint64_t active_ticket = 0; bool expects_response = false;
    Impl(oa_appmodel* model, std::string name, std::string version) : model(model), info("{\"name\":" + q(name) + ",\"version\":" + q(version) + '}') {
        if (!model || name.empty()) throw std::invalid_argument("MCP needs a model and server name");
    }
    void error(const std::string& id, int code, const std::string& message, const std::string& data = {}) {
        output.push_back({{active_ticket, retired ? "" : "{\"jsonrpc\":\"2.0\",\"id\":" + id + ",\"error\":{\"code\":" + std::to_string(code) + ",\"message\":" + q(message) + (data.empty() ? "" : ",\"data\":" + data) + "}}"}, true});
    }
    void notify(const std::string& method, const std::string& params = {}) {
        if (!retired) output.push_back({{0,"{\"jsonrpc\":\"2.0\",\"method\":" + q(method) + (params.empty() ? "" : ",\"params\":" + params) + '}'},false});
    }
    void answer(const Request& request, std::string value) {
        if (retired || (request.cancelled && request.discovered)) { output.push_back({{request.ticket,""},true}); return; }
        if (request.discovered) { auto fields = members(value); auto meta = members(value_or(fields,"_meta","{}")); meta[server_info] = info; fields["_meta"] = object(meta); fields["resultType"] = "\"complete\""; value = object(fields); }
        output.push_back({{request.ticket,"{\"jsonrpc\":\"2.0\",\"id\":" + request.id + ",\"result\":" + value + '}'},true});
    }
    Request request(const Message& msg) { return {msg.id, msg.key, {}, {}, generation(msg), false, active_ticket}; }
    void submit(const Message& msg, Request request, const std::string& name, const std::string& raw, bool person = false) {
        auto id = oa_appmodel_request_id(model); oa_appmodel_error failure{}; if (person) core::mark_person(model, id);
        oa_appmodel_status status;
        auto activation = activations.find(name);
        if (activation != activations.end()) {
            const auto& a = activation->second;
            try {
                auto input = native::from_json<native::ActivateRequest>("{\"application\":" + q(a.application) + ",\"verb\":" + q(name) + ",\"payload\":" + raw + "}");
                auto value = core::Json::parse(input.payload);
                if (input.payload.size() > 65536 || value.type != '{' || !core::schema_ok(core::Json::parse(a.verb.input_schema), value)) {
                    error(msg.id, -32602, "invalid activation arguments"); return;
                }
                status = core::submit_activation(model, id, a.callback, input.payload, &failure);
            } catch (const native::Refusal&) { error(msg.id, -32602, "invalid activation arguments"); return; }
              catch (const Refusal&) { error(msg.id, -32602, "invalid activation arguments"); return; }
        } else status = oa_appmodel_submit(model, id, bytes(name), bytes(raw), &failure);
        if (status == OA_APPMODEL_NOT_FOUND) { error(msg.id, -32602, "unknown tool"); return; }
        if (status == OA_APPMODEL_INVALID) {
            if (activation != activations.end()) error(msg.id,-32602,"invalid activation arguments");
            else error(msg.id,-32603,"Internal error");
            return;
        }
        if (status != OA_APPMODEL_OK) throw std::runtime_error("AppModel submit failed");
        pending.emplace(id, std::move(request));
    }
    void receive(const Message& msg) {
        if (msg.response || retired) return;
        if (!msg.has_id) {
            if (msg.method == "notifications/cancelled") {
                auto p = msg.params.find("requestId"); if (p == msg.params.end()) return;
                std::string key; try { key = request_key(p->second); } catch (const RpcError&) { return; }
                listens.erase(key); for (auto& item : pending) if (item.second.key == key) item.second.cancelled = true;
            }
            return;
        }
        expects_response = true;
        auto req = request(msg); const auto& method = msg.method;
        const std::set<std::string> legacy = {"initialize", "ping", "resources/subscribe", "resources/unsubscribe"};
        const std::set<std::string> discover = {"server/discover", "subscriptions/listen"};
        if ((req.discovered ? legacy : discover).count(method)) { error(msg.id, -32601, "Method not found"); return; }
        auto version_meta = "{\"_meta\":{" + q(model_meta) + ":{\"version\":" + q(kVersions.front()) + "}}}";
        if (method == "initialize") {
            auto asked = string_value(msg.params, "protocolVersion", msg.id); if (std::find(protocols.begin()+1, protocols.end(), asked) == protocols.end()) asked = protocols[1];
            initialized = true; detail = lists_detail(msg); version_meta.pop_back(); answer(req, "{\"protocolVersion\":" + q(asked) + ",\"capabilities\":" + capabilities + ",\"serverInfo\":" + info + ',' + version_meta.substr(1) + '}');
        } else if (method == "server/discover") {
            detail = lists_detail(msg); version_meta.pop_back(); answer(req, "{\"supportedVersions\":" + quoted_array(protocols) + ",\"capabilities\":" + capabilities + ",\"ttlMs\":0," + version_meta.substr(1) + '}');
        } else if (method == "ping") answer(req, "{}");
        else if (method == "tools/list" || method == "resources/list") { req.projection = method; submit(msg, req, method == "tools/list" ? "app_describe" : "app_contexts", "{}"); }
        else if (method == "tools/call") { auto name = string_value(msg.params, "name", msg.id, -32602, true); req.projection = "tool"; submit(msg, req, name, value_or(msg.params, "arguments", "{}"), by_person(msg)); }
        else if (method == "resources/templates/list") answer(req, R"({"resourceTemplates":[{"uriTemplate":"appmodel://{context}/entity/{id}","name":"entity","mimeType":"application/json"}]})");
        else if (method == "resources/subscribe" || method == "resources/unsubscribe") { auto uri = string_value(msg.params, "uri", msg.id); if (method == "resources/subscribe") subscribed.insert(uri); else subscribed.erase(uri); answer(req, "{}"); }
        else if (method == "subscriptions/listen") {
            auto p = msg.params.find("notifications"); if (p == msg.params.end()) throw RpcError{-32602, "Invalid params: notifications", msg.id};
            auto wanted = members(p->second, -32602, msg.id); Listen listen; listen.id = msg.id;
            listen.tools = value_or(wanted, "toolsListChanged", "false") == "true"; listen.contexts = value_or(wanted, "resourcesListChanged", "false") == "true";
            std::vector<std::string> agreed_uris;
            if (auto uris = wanted.find("resourceSubscriptions"); uris != wanted.end()) for (const auto& uri : string_items(uris->second)) if (listen.uris.insert(uri).second) agreed_uris.push_back(uri);
            std::vector<std::string> agreed; if (listen.tools) agreed.push_back("\"toolsListChanged\":true"); if (listen.contexts) agreed.push_back("\"resourcesListChanged\":true");
            if (!agreed_uris.empty()) agreed.push_back("\"resourceSubscriptions\":" + quoted_array(agreed_uris));
            std::string notifications = "{"; for (const auto& field : agreed) { if (notifications.size()>1) notifications += ','; notifications += field; } notifications += '}';
            auto tag = "\"_meta\":{" + q(subscription) + ':' + msg.id + '}'; notify("notifications/subscriptions/acknowledged", '{' + tag + ",\"notifications\":" + notifications + '}');
            if (agreed.empty()) answer(req, '{' + tag + '}'); else { listens[msg.key] = std::move(listen); expects_response = false; }
        } else if (method == "resources/read") {
            req.uri = string_value(msg.params, "uri", msg.id); req.projection = "resource";
            if (req.uri.compare(0,11,"appmodel://") != 0) { error(msg.id, req.discovered ? -32602 : -32002, "Resource not found", "{\"uri\":"+q(req.uri)+'}'); return; }
            auto path = req.uri.substr(11); auto slash = path.find('/'); auto context = percent_decode(path.substr(0,slash)); std::optional<std::string> entity = std::string{};
            if (slash != std::string::npos) { if (path.compare(slash,8,"/entity/") != 0 || path.size() == slash+8 || path.find('/',slash+8) != std::string::npos) context.reset(); else entity = percent_decode(path.substr(slash+8)); }
            if (!context || context->empty() || !entity) { error(msg.id, req.discovered ? -32602 : -32002, "Resource not found", "{\"uri\":"+q(req.uri)+'}'); return; }
            auto id = oa_appmodel_request_id(model); oa_appmodel_error failure{};
            if (oa_appmodel_resource(model,id,bytes(*context),bytes(*entity),&failure) != OA_APPMODEL_OK) throw std::runtime_error("AppModel resource failed"); pending.emplace(id,std::move(req));
        } else error(msg.id, -32601, "Method not found");
    }
};

McpSession::McpSession(oa_appmodel* model, std::string name, std::string version) : impl_(std::make_unique<Impl>(model,std::move(name),std::move(version))) {}
McpSession::~McpSession() { try { retire(); } catch (...) {} }
oa_appmodel_status McpSession::activation(std::string_view application, std::string_view record,
                                        uint64_t callback, oa_appmodel_error* error) {
    try {
        std::lock_guard<std::mutex> lock(impl_->mutex);
        if (impl_->retired) return OA_APPMODEL_CLOSED;
        if(record.size()>1048576){if(error)*error={"bound",0};return OA_APPMODEL_INVALID;}
        auto verb = registration::from_json<registration::ActivationVerb>(record);
        bool valid_name = !verb.name.empty() && verb.name.size() <= 64 && verb.name.front() >= 'a' && verb.name.front() <= 'z';
        for (char c : verb.name) if (!(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '_') valid_name = false;
        if (application.empty() || application.size() > 64 || !valid_name || !callback
                || verb.name.rfind("app_",0) == 0 || impl_->activations.count(verb.name) || impl_->activations.size() >= 128
                || core::has_command(impl_->model,verb.name)) {
            if(error)*error={"activation",0};return OA_APPMODEL_INVALID;
        }
        if(verb.input_schema.size()>65536){if(error)*error={"schema",0};return OA_APPMODEL_INVALID;}
        auto schema = core::Json::parse(verb.input_schema);
        if(schema.type!='{' || !core::schema_supported(schema)) {
            if(error)*error={"schema",0};return OA_APPMODEL_INVALID;
        }
        // First allocate the entry, then acquire exactly one registration
        // reference. A failed retain removes the unregistered entry.
        auto name=verb.name;
        auto inserted=impl_->activations.emplace(name,SessionActivation{std::string(application),std::move(verb),callback});
        auto status=core::retain_callback(impl_->model,callback);
        if(status!=OA_APPMODEL_OK){impl_->activations.erase(inserted.first);return status;}
        if(impl_->initialized)impl_->notify("notifications/tools/list_changed");
        for(const auto& entry:impl_->listens)if(entry.second.tools)
            impl_->notify("notifications/tools/list_changed","{\"_meta\":{"+q(subscription)+':'+entry.second.id+"}}");
        return OA_APPMODEL_OK;
    } catch(const registration::Refusal& refusal) { if(error)*error={refusal.word,refusal.offset};return OA_APPMODEL_INVALID; }
      catch(const Refusal& refusal) { if(error)*error={refusal.word,refusal.offset};return OA_APPMODEL_INVALID; }
      catch(...) { return OA_APPMODEL_INTERNAL; }
}
std::string McpSession::tool_kind(std::string_view name) {
    std::lock_guard<std::mutex> lock(impl_->mutex);
    const std::map<std::string,std::string> binding={{"app_describe","DescriptionResult"},{"app_contexts","ContextPage"},
        {"app_read","ContextSnapshot"},{"app_changes","ChangeBatch"},{"app_reveal","CommandResult"},
        {"app_undo","CommandResult"},{"app_job","CommandResult"}};
    auto known=binding.find(std::string(name));if(known!=binding.end())return known->second;
    if(impl_->activations.count(std::string(name)))return "HostActivationResult";
    return core::has_command(impl_->model,name)?"CommandResult":"";
}
bool McpSession::receive(std::string_view raw, uint64_t host_ticket) {
    std::lock_guard<std::mutex> lock(impl_->mutex); if (impl_->retired) return false;
    impl_->active_ticket = host_ticket; impl_->expects_response = false;
    std::optional<Message> message;
    try { message.emplace(raw); impl_->receive(*message); }
    catch (const RpcError& error) { impl_->expects_response = true; impl_->error(error.id,error.code,error.text,error.data); }
    catch (const Refusal&) { impl_->expects_response = true; impl_->error("null",-32700,"Parse error"); }
    catch (...) { impl_->expects_response = true; impl_->error(message ? message->id : "null",-32603,"Internal error"); }
    return impl_->expects_response;
}
bool McpSession::accept(const oa_appmodel_event& event, std::string_view canonical, uint64_t* host_ticket) {
    std::lock_guard<std::mutex> lock(impl_->mutex);
    if (host_ticket) { auto owner=impl_->pending.find(event.request);*host_ticket=owner==impl_->pending.end()?0:owner->second.ticket; }
    if (event.kind == OA_APPMODEL_REPLY || event.kind == OA_APPMODEL_FAULT) {
        auto found = impl_->pending.find(event.request); if (found == impl_->pending.end()) return false;
        auto req = found->second; impl_->pending.erase(found); impl_->active_ticket = req.ticket;
        if (impl_->retired || (req.cancelled && req.discovered)) { impl_->output.push_back({{req.ticket,""},true}); return true; }
        if (event.kind == OA_APPMODEL_FAULT) { impl_->error(req.id,-32603,"Internal error"); return true; }
        try {
            auto raw = std::string(canonical); std::string value; auto detail = core::take_detail(impl_->model, event.request);
            if (req.projection == "tool") {
                value = tool_result(raw);  // the detail beside an app: reason, for a gateway that listed it (FAC-M11)
                if (impl_->detail && !detail.empty()) { value.pop_back(); value += ",\"_meta\":{" + q(model_meta) + ":{\"detail\":" + q(detail) + "}}}"; }
            }
            else if (req.projection == "tools/list") value = tool_list(impl_->activations,raw);
            else if (req.projection == "resources/list") { auto page = decode_context_page(raw); std::vector<std::string> resources; for (const auto& entry : page.contexts) resources.push_back("{\"uri\":" + q(uri_of(entry.context.context)) + ",\"name\":" + q(entry.context.context) + ",\"title\":" + q(entry.title) + ",\"mimeType\":\"application/json\"}"); value = "{\"resources\":" + array(resources) + '}'; }
            else { auto record = core::Json::parse(raw); if (record.member_text("outcome") == "not_found" && (record.member_text("reason") == "entity" || record.member_text("reason") == "context")) { impl_->error(req.id,req.discovered ? -32602 : -32002,"Resource not found","{\"uri\":"+q(req.uri)+'}'); return true; } value = "{\"contents\":[{\"uri\":" + q(req.uri) + ",\"mimeType\":\"application/json\",\"text\":" + q(raw) + "}]}"; }
            impl_->answer(req,std::move(value));
        } catch (...) { impl_->error(req.id,-32603,"Internal error"); }
        return true;
    }
    if (impl_->retired) return false;
    std::string method, uri;
    if (event.kind == OA_APPMODEL_TOOLS) method = "notifications/tools/list_changed";
    else if (event.kind == OA_APPMODEL_CONTEXTS) method = "notifications/resources/list_changed";
    else if (event.kind == OA_APPMODEL_UPDATED) { method = "notifications/resources/updated"; try { auto raw = copied([&](auto* out,auto* error){return oa_appmodel_context_ref(impl_->model,event.context,out,error);}); uri = uri_of(decode_context_ref(raw).context); } catch (...) { return false; } }
    else return false;
    if (uri.empty() ? impl_->initialized : impl_->subscribed.count(uri) != 0) impl_->notify(method,uri.empty() ? "" : "{\"uri\":"+q(uri)+'}');
    for (const auto& entry : impl_->listens) { const auto& listen = entry.second; bool agreed = event.kind == OA_APPMODEL_TOOLS ? listen.tools : event.kind == OA_APPMODEL_CONTEXTS ? listen.contexts : listen.uris.count(uri) != 0; if (agreed) impl_->notify(method,"{"+std::string(uri.empty()?"":"\"uri\":"+q(uri)+',')+"\"_meta\":{"+q(subscription)+':'+listen.id+"}}"); }
    return false;
}
std::optional<McpFrame> McpSession::next_output() { std::lock_guard<std::mutex> lock(impl_->mutex); if (impl_->output.empty()) return {}; auto frame = std::move(impl_->output.front().frame); impl_->output.pop_front(); return frame; }
std::optional<std::string> McpSession::next_frame() { while(auto frame=next_output())if(!frame->bytes.empty())return std::move(frame->bytes);return {}; }
void McpSession::retire() { std::lock_guard<std::mutex> lock(impl_->mutex); impl_->retired = true; for(auto it=impl_->output.begin();it!=impl_->output.end();)if(it->terminal){it->frame.bytes.clear();++it;}else it=impl_->output.erase(it);impl_->subscribed.clear();impl_->listens.clear();
    for(auto it=impl_->activations.begin();it!=impl_->activations.end();) {
        if(core::retire_callback(impl_->model,it->second.callback)!=OA_APPMODEL_OK)throw std::runtime_error("AppModel callback retirement failed");
        it=impl_->activations.erase(it);
    }
}

} // namespace abstraction::facade::appmodel

namespace {
oa_appmodel_status mcp_metadata_copy(const std::string& value, oa_appmodel_buffer* out) {
    if (!out) return OA_APPMODEL_INVALID;
    out->size=value.size();
    if (out->capacity<value.size()) return OA_APPMODEL_BUFFER;
    if (!out->data&&!value.empty()) return OA_APPMODEL_INVALID;
    std::copy(value.begin(),value.end(),out->data);return OA_APPMODEL_OK;
}
}
extern "C" {
oa_appmodel_status oa_appmodel_annotations(oa_appmodel_bytes command_class,int idempotent,oa_appmodel_buffer* out) {
    try {
        if (!command_class.data&&command_class.size) return OA_APPMODEL_INVALID;
        return mcp_metadata_copy(abstraction::facade::appmodel::hints(command_class.size?std::string(command_class.data,command_class.size):std::string{},idempotent!=0),out);
    } catch (...) { return OA_APPMODEL_INTERNAL; }
}
oa_appmodel_status oa_appmodel_protocol_versions(oa_appmodel_buffer* out) {
    try { return mcp_metadata_copy(abstraction::facade::appmodel::quoted_array(abstraction::facade::appmodel::protocols),out); }
    catch (...) { return OA_APPMODEL_INTERNAL; }
}
oa_appmodel_status oa_appmodel_tool_classes(oa_appmodel_buffer* out) {
    try { std::string raw="{";for(const auto& entry:abstraction::facade::appmodel::tool_classes()){if(raw.size()>1)raw+=',';raw+=abstraction::facade::appmodel::q(entry.first)+':'+abstraction::facade::appmodel::q(entry.second);}raw+='}';return mcp_metadata_copy(raw,out); }
    catch(...) { return OA_APPMODEL_INTERNAL; }
}
oa_appmodel_status oa_appmodel_tool_result(oa_appmodel_bytes record_kind,oa_appmodel_bytes canonical_record,oa_appmodel_buffer* out) {
    namespace am=abstraction::facade::appmodel;
    namespace apps=abstraction::facade::applications;
    try {
        if ((!record_kind.data&&record_kind.size)||(!canonical_record.data&&canonical_record.size)) return OA_APPMODEL_INVALID;
        std::string kind=record_kind.size?std::string(record_kind.data,record_kind.size):std::string{};
        std::string raw=canonical_record.size?std::string(canonical_record.data,canonical_record.size):std::string{};
        if(kind=="DescriptionResult")am::from_json<am::DescriptionResult>(raw);
        else if(kind=="ContextPage")am::from_json<am::ContextPage>(raw);
        else if(kind=="ContextSnapshot")am::from_json<am::ContextSnapshot>(raw);
        else if(kind=="ChangeBatch")am::from_json<am::ChangeBatch>(raw);
        else if(kind=="CommandResult")am::from_json<am::CommandResult>(raw);
        else if(kind=="HostActivationResult")apps::from_json<apps::HostActivationResult>(raw);
        else return OA_APPMODEL_INVALID;
        return mcp_metadata_copy(am::tool_result(raw),out);
    } catch(const am::Refusal&) { return OA_APPMODEL_INVALID; }
      catch(const apps::Refusal&) { return OA_APPMODEL_INVALID; }
      catch(...) { return OA_APPMODEL_INTERNAL; }
}
}
