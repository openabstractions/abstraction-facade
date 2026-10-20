#include <abstraction/facade/appmodel.h>
#include "appmodel_json.hpp"
#include "appmodel_lifetime.hpp"
#include "appmodel_ready.hpp"
#include <abstraction/facade/applications/rec.h>
#include <chrono>
#include <condition_variable>
#include <deque>
#include <memory>
#include <limits>
#include <mutex>
#include <optional>
#include <thread>

namespace am = abstraction::facade::appmodel;
namespace native = abstraction::facade::applications;
namespace impl = abstraction::facade::appmodel::core;
using impl::Json;
namespace {
constexpr size_t frame_limit = 1048576;
struct Invalid { const char* word; };
oa_appmodel_status copy(const std::string&, oa_appmodel_buffer*);
std::string bytes(oa_appmodel_bytes b) {
    if ((!b.data && b.size) || b.size > frame_limit) throw Invalid{"bound"};
    return b.size ? std::string(b.data, b.size) : std::string();
}
bool name_ok(const std::string& s) {
    if (s.empty() || s.size() > 64 || s[0] < 'a' || s[0] > 'z') return false;
    for (char c : s) if (!(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '_') return false;
    return true;
}
// An application's own cause (FAC-M11): the reason app:<word> and, only beside
// it, one sentence of at most 256 bytes of UTF-8 with no control characters.
bool app_reason(const std::string& reason) { return reason.size() > 4 && reason.compare(0, 4, "app:") == 0 && name_ok(reason.substr(4)); }
bool detail_ok(const std::string& s) {  // C0, DEL and C1 (U+0080..U+009F, encoded C2 80..C2 9F) are control characters
    if (s.size() > 256 || !am::detail::valid_utf8(s)) return false;
    for (size_t i = 0; i < s.size(); ++i) { const auto c = static_cast<unsigned char>(s[i]); if (c < 0x20 || c == 0x7F || (c == 0xC2 && static_cast<unsigned char>(s[i + 1]) <= 0x9F)) return false; }
    return true;
}
std::string cause_detail(const std::string& reason, const std::string& detail) { return app_reason(reason) && detail_ok(detail) ? detail : std::string(); }
template<class T> std::vector<T> records(const std::string& text) {
    auto list = Json::parse(text); if (list.type != '[') throw Invalid{"projection"};
    std::vector<T> out; for (const auto& item : list.array) out.push_back(am::from_json<T>(item.raw));
    return out;
}
bool related(const std::string& a, const std::string& b) {
    return a == b || (a.size() > b.size() && a.compare(0, b.size() + 1, b + '/') == 0)
        || (b.size() > a.size() && b.compare(0, a.size() + 1, a + '/') == 0);
}
void empty_record(const std::string& body) {
    size_t first = std::string::npos;
    try {
        am::detail::Reader r{body}; r.skip_ws();
        if (r.at() == '{') {
            ++r.pos; r.skip_ws();
            if (r.at() == '"') { r.str(); r.skip_ws(); if (r.at() == ':') { ++r.pos; r.skip_ws(); first = r.pos; } }
        }
    } catch (const am::Refusal&) {}
    // An empty tool record reads as an Envelope's member grammar; from_json would add members = "one".
    try { am::detail::Reader r{body}; r.skip_ws(); am::detail::decode_envelope(r); r.skip_ws(); if (r.pos < r.buf.size()) r.refuse("trailing_bytes"); }
    catch (const am::Refusal& e) {
        if (first != std::string::npos && e.offset >= first) throw am::Refusal("unknown_field", first);
        throw;
    }
    if (first != std::string::npos) throw am::Refusal("unknown_field", first);
}
void supported_schema(const std::string& raw) {
    if (raw.size() > 65536) throw Invalid{"schema"};
    auto schema = Json::parse(raw);
    if (schema.type != '{' || !impl::schema_supported(schema)) throw Invalid{"schema"};
}
am::CommandResult result(am::CommandOutcome word, const std::string& reason = {}, const std::string& revision = {}) {
    am::CommandResult out; out.outcome = word; out.reason = reason; out.revision = revision; return out;
}
struct Event { oa_appmodel_event meta{}; std::string body; };
struct Step { am::Change record; std::vector<std::string> paths; bool gap = false; };
struct Proposal { std::string command, arguments, revision, summary; uint64_t order; };
struct Group { uint64_t callback; std::vector<std::string> revisions, paths; };
struct Key { std::string fingerprint; std::optional<am::CommandResult> answer; std::vector<uint64_t> waiting; bool fault=false; std::string detail; };
struct Context {
    uint64_t handle; std::string name, title, epoch, revision;
    bool closed = false, retired = false; uint64_t running = 0; size_t in_flight = 0;
    std::map<std::string, am::Entity> entities;
    std::vector<am::Collection> collections;
    std::map<std::string, am::Selection> selections;
    Json projection;
    std::deque<Step> history;
    std::map<std::string, Proposal> proposals;
    std::map<std::string, Group> groups;
    std::map<std::string, Key> keys;
    std::deque<std::string> key_order;
    std::deque<uint64_t> queue;
};
struct Call {
    uint64_t handle, request; std::shared_ptr<Context> context;
    uint64_t outer = 0;
    bool person = false, issued = false, by_person = false;
    std::string method, epoch, before, key, fingerprint;
    am::Invocation invocation;
    am::CommandSpec spec;
    uint64_t callback = 0;
    oa_appmodel_event_kind kind = OA_APPMODEL_COMMAND;
    std::string body;
    std::vector<std::string> revisions, paths;
};
struct Job {
    uint64_t handle; std::string id, epoch; std::shared_ptr<Context> context;
    am::CommandOutcome state = am::CommandOutcome::Accepted;
    std::string effects, reason; bool accepted = false, held = true;
};
struct Wait { uint64_t request; am::ChangesRequest input; std::shared_ptr<Context> context; std::chrono::steady_clock::time_point deadline; };
struct Cause { std::string name, epoch, reason, detail; };  // a context closed with context_close_cause
}

struct oa_appmodel {
    std::mutex mutex;
    std::string instance;
    am::ContextBounds bounds;
    std::vector<std::string> extensions;
    std::map<std::string, am::Kind> kinds;
    std::map<std::string, std::pair<am::CommandSpec, uint64_t>> commands;
    std::map<uint64_t,size_t> callback_owners;
    std::set<uint64_t> retired_callbacks;
    std::map<uint64_t, std::shared_ptr<Context>> contexts;
    std::map<std::string, uint64_t> names;
    std::deque<uint64_t> recent;
    // The 64 latest contexts closed with a cause, answered unavailable with it (FAC-M11).
    std::deque<Cause> causes;
    std::map<uint64_t, Call> calls;
    std::map<uint64_t, Job> jobs;
    std::deque<uint64_t> finished_jobs;
    std::vector<Wait> waits;
    std::deque<Event> events;
    // ABI3 readiness: signalled while next() has work. The timer thread
    // signals at the earliest app_changes wait deadline; it holds the state
    // mutex only to read the deadlines and set the object.
    impl::Ready ready;
    std::thread timer;
    std::condition_variable timer_wake;
    bool stopping = false;
    std::set<uint64_t> requests, person_requests;
    std::map<uint64_t, std::string> details;  // beside an answer's app: reason, by request, for the MCP session
    using Id = uint64_t;
    Id next_id = 1;
    size_t sessions = 0;
    bool closed = false;

    static constexpr const char* revision_prefix = "r";
    static std::string id_text(const char* prefix, Id value) { return prefix + std::to_string(value); }
    std::string id(const char* prefix) { return id_text(prefix, next_id++); }
    static std::string maximum_revision() { return id_text(revision_prefix, std::numeric_limits<Id>::max()); }
    bool extension(const std::string& s) const { return std::find(extensions.begin(), extensions.end(), s) != extensions.end(); }
    void command_name(const std::string& name) const {
        auto dot=name.find('.');
        if(name.size()<3 || name.size()>128 || dot==std::string::npos || !name_ok(name.substr(0,dot)) || !name_ok(name.substr(dot+1)) || commands.count(name) || commands.size()>=128) throw Invalid{"name"};
        if(!kinds.count(name.substr(0,dot))) throw Invalid{"kind"};
    }
    size_t owned_work() const {size_t count=requests.size();for(const auto& job:jobs)if(job.second.held && job.second.state==am::CommandOutcome::Accepted)++count;return count;}
    std::shared_ptr<Context> context(uint64_t h) {
        auto p = contexts.find(h); if (p == contexts.end()) throw Invalid{"context"}; return p->second;
    }
    am::ContextRef ref(const Context& c) const { return {instance, c.name, c.epoch}; }
    // A call naming a closed context: its kept cause, else not_found/context.
    const Cause* cause_of(const std::string& name, const std::string& epoch) const { for (const auto& k : causes) if (k.name == name && k.epoch == epoch) return &k; return nullptr; }
    am::CommandResult closed_answer(const std::string& name, const std::string& epoch) const {
        auto k = cause_of(name, epoch); return k ? result(am::CommandOutcome::Unavailable, k->reason) : result(am::CommandOutcome::NotFound, "context");
    }
    // The detail beside an answer naming r: its kept cause's sentence.
    std::string detail_of(const std::string& reason, const am::ContextRef& r) const { auto k = app_reason(reason) ? cause_of(r.context, r.epoch) : nullptr; return k ? k->detail : std::string(); }
    void close_context(Context& c) { c.closed = true; release(c); event(OA_APPMODEL_UPDATED, c.handle); event(OA_APPMODEL_CONTEXTS); retire_context(c); }
    void event(oa_appmodel_event_kind kind, uint64_t c = 0, uint64_t call = 0,
               uint64_t request = 0, uint64_t callback = 0, std::string body = {}) {
        if (kind == OA_APPMODEL_UPDATED || kind == OA_APPMODEL_CONTEXTS || kind == OA_APPMODEL_TOOLS)
            for (const auto& e : events) if (e.meta.kind == kind && e.meta.context == c) return;
        events.push_back({{kind, c, call, request, callback}, std::move(body)});
    }
    void reply(uint64_t request, const std::string& body, const std::string& detail = {}) {
        if (!detail.empty() && details.emplace(request, detail).second && details.size() > 1024) details.erase(details.begin()); event(OA_APPMODEL_REPLY, 0, 0, request, 0, body); }
    template<class Reading> void reply_reading(uint64_t request, const Reading& r) { reply(request, am::to_json(r), detail_of(r.reason, r.context)); }
    void invalid_reply(uint64_t request, const std::string& method, const std::string& reason) {
        if (method == "app_describe") { am::DescriptionResult out; out.outcome = am::ReadingOutcome::Invalid; out.reason = reason; reply(request, am::to_json(out)); }
        else if (method == "app_contexts") { am::ContextPage out; out.outcome = am::ReadingOutcome::Invalid; out.reason = reason; reply(request, am::to_json(out)); }
        else if (method == "app_read") { am::ContextSnapshot out; out.outcome = am::ReadingOutcome::Invalid; out.reason = reason; reply(request, am::to_json(out)); }
        else if (method == "app_changes") { am::ChangeBatch out; out.outcome = am::ReadingOutcome::Invalid; out.reason = reason; reply(request, am::to_json(out)); }
        else reply(request, am::to_json(result(am::CommandOutcome::Invalid, reason)));
    }
    void release(Context& c) {
        for (const auto& p : c.groups) event(OA_APPMODEL_RELEASE, c.handle, 0, 0, p.second.callback);
        c.groups.clear();
        for (auto& p : jobs) if (p.second.context.get() == &c && p.second.state != am::CommandOutcome::Accepted) p.second.context.reset();
    }
    void release_callbacks() {
        for (auto i = retired_callbacks.begin(); i != retired_callbacks.end();) {
            bool held = callback_owners.count(*i)!=0; for(const auto& p:commands)if(p.second.second==*i)held=true;
            for (const auto& p : calls) if (p.second.callback == *i) held = true;
            if (!held) { event(OA_APPMODEL_RELEASE, 0, 0, 0, *i); i = retired_callbacks.erase(i); } else ++i;
        }
    }
    void retire_context(Context& c) {
        if (!c.closed || c.retired) return;
        for (const auto& p : calls) if (p.second.context.get() == &c) return;
        c.retired = true; event(OA_APPMODEL_CONTEXT_RETIRED, c.handle);
    }
    oa_appmodel_status project(Context& c, oa_appmodel_projection input, bool initial, uint64_t own = 0, oa_appmodel_buffer* patch = nullptr) {
        auto entities = records<am::Entity>(bytes(input.entities));
        auto collections = records<am::Collection>(bytes(input.collections));
        std::map<std::string, am::Entity> held;
        Json projection = Json::parse("{\"entities\":{},\"collections\":{}}");
        projection.modified = true; projection.object["entities"].modified = true; projection.object["collections"].modified = true;
        for (auto& entity : entities) {
            auto kind = kinds.find(entity.kind);
            if (kind == kinds.end() || entity.id.empty() || entity.id.size() > 128
                || entity.label.size() > 256 || held.count(entity.id)) throw Invalid{"entity"};
            auto properties = Json::parse(entity.properties);
            if (properties.type != '{' || !impl::schema_ok(Json::parse(kind->second.schema), properties)) throw Invalid{"entity"};
            for (const auto& field : kind->second.fields)
                if ((field.role == am::FieldRole::Secret || field.role == am::FieldRole::Ephemeral) && properties.object.erase(field.name)) properties.modified = true;
            entity.properties = properties.encode();
            auto published = Json::parse(am::to_json(entity));
            if (entity.parent.empty()) { published.object.erase("parent"); published.modified = true; }
            projection.object["entities"].object.emplace(entity.id, std::move(published));
            held.emplace(entity.id, entity);
        }
        std::vector<am::Collection> kept;
        std::set<std::pair<std::string, std::string>> seen;
        for (auto& collection : collections) {
            if (collection.ids.empty()) continue;
            if (!kinds.count(collection.kind) || (!collection.parent.empty() && !held.count(collection.parent))
                || !seen.emplace(collection.parent, collection.kind).second) throw Invalid{"collection"};
            std::set<std::string> ids;
            for (const auto& entity : collection.ids) {
                auto p = held.find(entity);
                if (p == held.end() || p->second.kind != collection.kind || !ids.insert(entity).second) throw Invalid{"collection"};
            }
            auto& parent = projection.object["collections"].object[collection.parent]; parent.type = '{'; parent.modified = true;
            std::vector<std::string> raw; for (const auto& s : collection.ids) raw.push_back(impl::quote(s));
            parent.object[collection.kind] = Json::parse(impl::joined(raw)); kept.push_back(collection);
        }
        std::vector<std::string> ops, paths;
        if (!initial) impl::diff(c.projection, projection, "", ops, paths, extension("collection_delta"));
        if (!initial && ops.empty()) {if(patch)patch->size=0;return OA_APPMODEL_OK;}
        auto encoded=impl::joined(ops);
        if(patch){auto status=copy(encoded,patch);if(status!=OA_APPMODEL_OK)return status;}
        const auto before = c.revision;
        auto revision = id(revision_prefix);
        c.projection = std::move(projection); c.entities = std::move(held); c.collections = std::move(kept);
        c.revision = revision;
        if (initial) return OA_APPMODEL_OK;
        Step step{{before, revision, encoded}, paths};
        step.gap = am::to_json(step.record).size() > static_cast<size_t>(bounds.change_bytes);
        c.history.push_back(std::move(step));
        while (c.history.size() > static_cast<size_t>(bounds.retained_revisions)) c.history.pop_front();
        if (own) {
            auto p = calls.find(own);
            if (p == calls.end() || p->second.context.get() != &c) throw Invalid{"call"};
            p->second.revisions.push_back(revision);
            p->second.paths.insert(p->second.paths.end(), paths.begin(), paths.end());
        }
        touch(c.handle); event(OA_APPMODEL_UPDATED, c.handle);
        return OA_APPMODEL_OK;
    }
    void touch(uint64_t h) {
        recent.erase(std::remove(recent.begin(), recent.end(), h), recent.end()); recent.push_back(h);
    }
    am::ChangeBatch changes(const am::ChangesRequest& r, bool use = true) {
        am::ChangeBatch out; out.context = r.context;
        am::CommandResult refusal; auto c = resolve(r.context, refusal, use);
        if (!c) { out.outcome = *am::parse_reading_outcome(std::string(am::wire_name(refusal.outcome))); out.reason = refusal.reason; return out; }
        out.revision = c->revision; out.outcome = am::ReadingOutcome::Page;
        if (r.wait_ms < 0 || r.wait_ms > 30000) { out.outcome = am::ReadingOutcome::Invalid; out.reason = "wait_ms"; return out; }
        if (r.after_revision == c->revision) return out;
        auto first = std::find_if(c->history.begin(), c->history.end(), [&](const Step& s) { return s.record.base_revision == r.after_revision; });
        if (r.after_revision.empty() || first == c->history.end() || std::any_of(first, c->history.end(), [](const Step& s) { return s.gap; })) {
            out.outcome = am::ReadingOutcome::Gap; out.reason = "after_revision"; return out;
        }
        size_t page_bytes = 0, revision_bytes = 0;
        std::string indentation; am::detail::pad(indentation, 2);
        for (auto i = first; i != c->history.end(); ++i) {
            std::string revision; am::detail::esc(revision, i->record.revision);
            if (!out.changes.empty()) {
                std::string change; am::detail::enc_change(change, i->record, 2);
                // enc_list at depth 1 appends a comma, newline and depth-2
                // indentation before this record. Only the batch revision's
                // quoted bytes change elsewhere in the already-sized shell.
                const auto candidate = page_bytes - revision_bytes + revision.size()
                    + change.size() + indentation.size() + 2;
                if (candidate > static_cast<size_t>(bounds.snapshot_bytes)) break;
                page_bytes = candidate;
            }
            out.changes.push_back(i->record); out.revision = i->record.revision;
            // The first retained change is always returned, including when it
            // alone exceeds snapshot_bytes. Size that complete shell once.
            if (out.changes.size() == 1) page_bytes = am::to_json(out).size();
            revision_bytes = revision.size();
        }
        return out;
    }
    // A wait is due when next() would answer it now.
    bool wait_due(const Wait& w) {
        if (std::chrono::steady_clock::now() >= w.deadline) return true;
        auto answer = changes(w.input, false);
        return answer.outcome != am::ReadingOutcome::Page || !answer.changes.empty();
    }
    // Recompute readiness after every state change, under the state mutex.
    // A wait whose check fails reads as due, so next() reports the failure.
    void signal() noexcept {
        bool due = !events.empty();
        for (size_t i = 0; !due && i < waits.size(); ++i) {
            try { due = wait_due(waits[i]); } catch (...) { due = true; }
        }
        ready.set(due);
    }
    // Signals every deadline already passed, then sleeps until the earliest
    // deadline still ahead. A passed deadline stays signalled until next()
    // answers it, so with none ahead the timer sleeps until add_wait or
    // destroy wakes it.
    void timer_loop() {
        std::unique_lock<std::mutex> lock(mutex);
        while (!stopping) {
            auto now = std::chrono::steady_clock::now();
            signal();
            std::optional<std::chrono::steady_clock::time_point> earliest;
            for (const auto& w : waits) if (w.deadline > now && (!earliest || w.deadline < *earliest)) earliest = w.deadline;
            if (earliest) timer_wake.wait_until(lock, *earliest);
            else timer_wake.wait(lock);
        }
    }
    void add_wait(Wait w) {
        if (!timer.joinable()) timer = std::thread([this] { timer_loop(); });
        waits.push_back(std::move(w));
        timer_wake.notify_one();
    }
    void flush_waits() {
        for (size_t i = 0; i < waits.size();) {
            auto answer = changes(waits[i].input, false);
            if (answer.outcome != am::ReadingOutcome::Page || !answer.changes.empty() || std::chrono::steady_clock::now() >= waits[i].deadline) {
                reply_reading(waits[i].request, answer); --waits[i].context->in_flight;
                waits.erase(waits.begin() + i);
            } else ++i;
        }
    }
    void read_changes(uint64_t request, const am::ChangesRequest& r) {
        auto answer = changes(r); am::CommandResult refusal; auto c = resolve(r.context, refusal, false);
        if (c && answer.outcome != am::ReadingOutcome::Invalid && c->in_flight >= static_cast<size_t>(bounds.calls_in_flight)) {
            answer.outcome = am::ReadingOutcome::Exhausted; answer.reason = "bound:calls_in_flight"; answer.changes.clear();
        }
        if (c && answer.outcome == am::ReadingOutcome::Page && answer.changes.empty() && r.wait_ms > 0) {
            if (c->in_flight >= static_cast<size_t>(bounds.calls_in_flight)) {
                answer.outcome = am::ReadingOutcome::Exhausted; answer.reason = "bound:calls_in_flight";
            } else {
                add_wait({request, r, c, std::chrono::steady_clock::now() + std::chrono::milliseconds(r.wait_ms)}); ++c->in_flight; return;
            }
        }
        reply_reading(request, answer);
    }
    std::shared_ptr<Context> resolve(const am::ContextRef& r, am::CommandResult& refusal, bool use = true) {
        if (r.context.empty() || r.context.size() > 64 || r.epoch.empty() || r.epoch.size() > 64) {
            refusal = result(am::CommandOutcome::Invalid, r.context.empty() || r.context.size() > 64 ? "context" : "epoch"); return {};
        }
        if (r.instance != instance) { refusal = result(am::CommandOutcome::Stale, "instance"); return {}; }
        if (closed) { refusal = result(am::CommandOutcome::Unavailable, "closed"); return {}; }
        auto p = names.find(r.context);
        if (p == names.end() || contexts.at(p->second)->closed) { refusal = closed_answer(r.context, r.epoch); return {}; }
        auto c = contexts.at(p->second);
        if (c->epoch != r.epoch) { refusal = result(am::CommandOutcome::Stale, "epoch"); return {}; }
        if (use) touch(c->handle); return c;
    }
    am::ContextSnapshot snapshot(const am::ReadRequest& r, bool counted = false, bool preliminary = false,
                                const std::map<std::string, am::Entity>* live = nullptr) {
        am::ContextSnapshot out; out.context = r.context;
        am::CommandResult failure; auto c = resolve(r.context, failure);
        auto fail = [&](const std::string& word, const std::string& reason) {
            out.outcome = *am::parse_reading_outcome(word); out.reason = reason;
            out.entities.clear(); out.collections.clear(); out.selections.clear(); out.cursor.clear(); return out;
        };
        if (!c) return fail(std::string(am::wire_name(failure.outcome)), failure.reason);
        out.revision = c->revision;
        if (r.entities.size() > 256 || r.limit < 1 || r.limit > 1024) return fail("invalid", r.entities.size() > 256 ? "entities" : "limit");
        if (!counted && c->in_flight >= static_cast<size_t>(bounds.calls_in_flight)) return fail("exhausted", "bound:calls_in_flight");
        size_t offset = 0;
        if (!r.cursor.empty()) {
            auto slash = r.cursor.rfind('/');
            if (slash == std::string::npos || r.cursor.size() - slash - 1 > 7 || slash + 1 == r.cursor.size()) return fail("invalid", "cursor");
            auto tail = r.cursor.substr(slash + 1);
            if (tail.find_first_not_of("0123456789") != std::string::npos) return fail("invalid", "cursor");
            if (r.cursor.substr(0, slash) != c->revision) return fail("conflict", "cursor");
            offset = static_cast<size_t>(std::stoul(tail));
            if(std::to_string(offset)!=tail) return fail("invalid", "cursor");
        }
        std::vector<std::string> ids = r.entities;
        for (const auto& entity : ids) if (!c->entities.count(entity)) return fail("not_found", "entity");
        if (ids.empty()) for (const auto& p : c->entities) ids.push_back(p.first);
        if (!r.cursor.empty() && offset >= ids.size()) return fail("invalid", "cursor");
        out.outcome = am::ReadingOutcome::Page;
        if (preliminary) return out;
        if (r.entities.empty() && r.cursor.empty()) {
            out.collections = c->collections;
            std::sort(out.collections.begin(), out.collections.end(), [](const auto& a, const auto& b) { return std::tie(a.parent, a.kind) < std::tie(b.parent, b.kind); });
            for (const auto& p : c->selections) out.selections.push_back(p.second);
        }
        auto cursor = [&](size_t n) { return n < ids.size() ? c->revision + '/' + std::to_string(n) : std::string(); };
        out.cursor = cursor(offset);
        if (am::to_json(out).size() > static_cast<size_t>(bounds.snapshot_bytes)) return fail("exhausted", "bound:snapshot_bytes");
        for (size_t n = offset; n < ids.size() && n - offset < static_cast<size_t>(r.limit); ++n) {
            auto entity = c->entities.at(ids[n]);
            if (live && live->count(entity.id)) {
                const auto& current = live->at(entity.id); auto properties = Json::parse(entity.properties), actual = Json::parse(current.properties);
                const auto schema = Json::parse(kinds.at(entity.kind).schema);
                auto declared = schema.get("properties"), additional = schema.get("additionalProperties"), required = schema.get("required");
                for (const auto& field : kinds.at(entity.kind).fields) if (field.role == am::FieldRole::Ephemeral) {
                    if (current.kind != entity.kind || actual.type != '{') return fail("unavailable", "internal");
                    auto value = actual.get(field.name); auto shape = declared ? declared->get(field.name) : nullptr;
                    bool needed = required && std::any_of(required->array.begin(), required->array.end(), [&](const Json& v) { return v.text() == field.name; });
                    if ((!value && needed) || (value && (shape ? !impl::schema_ok(*shape, *value) : additional && !impl::schema_ok(*additional, *value)))) return fail("unavailable", "internal");
                    if (value) { properties.object[field.name] = *value; properties.modified = true; }
                }
                entity.properties = properties.encode();
            }
            out.entities.push_back(entity); out.cursor = cursor(n + 1);
            if (am::to_json(out).size() > static_cast<size_t>(bounds.snapshot_bytes)) {
                out.entities.pop_back(); out.cursor = cursor(n);
                if (out.entities.empty()) {
                    auto alone = out; alone.collections.clear(); alone.selections.clear(); alone.entities.push_back(entity); alone.cursor = cursor(n + 1);
                    if ((out.collections.empty() && out.selections.empty()) || am::to_json(alone).size() > static_cast<size_t>(bounds.snapshot_bytes)) return fail("exhausted", "bound:snapshot_bytes");
                }
                break;
            }
        }
        return out;
    }
    void read(uint64_t request, const am::ReadRequest& input) {
        auto checked = snapshot(input, false, true);
        if (checked.outcome != am::ReadingOutcome::Page) { reply_reading(request, checked); return; }
        auto c = contexts.at(names.at(input.context.context)); auto h = next_id++;
        Call call{}; call.handle = h; call.request = request; call.context = c; call.epoch = c->epoch;
        call.kind = OA_APPMODEL_READ; call.body = am::to_json(input); call.invocation.context = input.context;
        calls.emplace(h, std::move(call)); ++c->in_flight; event(OA_APPMODEL_READ, c->handle, h, request, 0, am::to_json(input));
    }
    void settle(uint64_t h, am::CommandResult answer, bool fault = false, const std::string& detail = {}) {
        auto call = calls.at(h); auto c = call.context;
        if(fault)event(OA_APPMODEL_FAULT,0,0,call.request);else reply(call.request, am::to_json(answer), detail);
        if (!call.key.empty()) {
            auto p = c->keys.find(call.key);
            if (p != c->keys.end()) {
                for (auto request : p->second.waiting) {if(fault)event(OA_APPMODEL_FAULT,0,0,request);else reply(request, am::to_json(answer), detail);}
                p->second.waiting.clear(); p->second.answer = answer; p->second.fault=fault; p->second.detail = detail;
                if (answer.outcome == am::CommandOutcome::Exhausted || answer.outcome == am::CommandOutcome::Unavailable) c->keys.erase(p);
            }
        }
        if (c->in_flight) --c->in_flight;
        if (c->running == h) c->running = call.outer;
        calls.erase(h);
        retire_context(*c);
        release_callbacks();
        start(*c);
    }
    void start(Context& c) {
        if (c.running || c.queue.empty()) return;
        auto h = c.queue.front(); c.queue.pop_front(); c.running = h;
        auto& call = calls.at(h); am::CommandResult refusal;
        if (!resolve(call.invocation.context, refusal)) { settle(h, refusal, false, detail_of(refusal.reason, call.invocation.context)); return; }
        auto fail = [&](am::CommandOutcome word, const std::string& reason) { settle(h, result(word, reason, c.revision)); };
        const auto& inv = call.invocation;
        if (call.person) call.invocation.expected_revision = c.revision;
        if (call.kind == OA_APPMODEL_UNDO) {
            auto input = am::from_json<am::UndoRequest>(call.body);
            if (!extension("undo")) { fail(am::CommandOutcome::Unsupported, "undo"); return; }
            if (input.expected_revision.empty() || input.idempotency_key.empty()) { fail(am::CommandOutcome::Invalid, input.expected_revision.empty() ? "expected_revision" : "idempotency_key"); return; }
            if (input.expected_revision != c.revision) { fail(am::CommandOutcome::Conflict, "expected_revision"); return; }
            auto group = c.groups.find(input.undo_group);
            if (group == c.groups.end()) { fail(am::CommandOutcome::NotFound, "undo_group"); return; }
            const auto& g = group->second;
            auto first = std::find_if(c.history.begin(), c.history.end(), [&](const Step& s) { return s.record.revision == g.revisions.front(); });
            bool conflict = first == c.history.end();
            if (!conflict) for (auto i = first + 1; i != c.history.end(); ++i)
                if (std::find(g.revisions.begin(), g.revisions.end(), i->record.revision) == g.revisions.end())
                    for (const auto& p : g.paths) for (const auto& q : i->paths) if (related(p, q)) conflict = true;
            if (conflict) { fail(am::CommandOutcome::Conflict, "undo_group"); return; }
            call.callback = g.callback; c.groups.erase(group);
        }
        if (call.kind != OA_APPMODEL_COMMAND) { call.before = c.revision; call.epoch = c.epoch; event(call.kind, c.handle, h, call.request, call.callback, call.body); return; }
        if (inv.arguments.size() > 65536 || inv.idempotency_key.size() > 128) { fail(am::CommandOutcome::Invalid, inv.arguments.size() > 65536 ? "arguments" : "idempotency_key"); return; }
        if (call.spec.name.empty()) { fail(am::CommandOutcome::Unsupported, "command"); return; }
        auto cls = call.spec.class_; const bool apply = inv.mode == am::InvokeMode::Apply;
        if (!inv.proposal.empty() && cls == am::CommandClass::Propose) { fail(am::CommandOutcome::Invalid, "proposal"); return; }
        if (!apply && !call.spec.proposable && cls != am::CommandClass::Propose) { fail(am::CommandOutcome::Unsupported, "mode"); return; }
        if (apply && (cls == am::CommandClass::Edit || cls == am::CommandClass::Commit || cls == am::CommandClass::Destroy) && inv.expected_revision.empty()) { fail(am::CommandOutcome::Invalid, "expected_revision"); return; }
        if (!call.person && apply && cls != am::CommandClass::Read && cls != am::CommandClass::Reveal && cls != am::CommandClass::Propose && inv.idempotency_key.empty()) { fail(am::CommandOutcome::Invalid, "idempotency_key"); return; }
        Json arguments;
        try { arguments = Json::parse(inv.arguments.empty() ? "{}" : inv.arguments); }
        catch (...) { fail(am::CommandOutcome::Invalid, "arguments"); return; }
        if (inv.proposal.empty() && (arguments.type != '{' || !impl::schema_ok(Json::parse(call.spec.input_schema), arguments))) { fail(am::CommandOutcome::Invalid, "arguments"); return; }
        if (!inv.proposal.empty()) {
            auto p = c.proposals.find(inv.proposal);
            if (p == c.proposals.end()) { fail(am::CommandOutcome::NotFound, "proposal"); return; }
            if (p->second.command != call.method || arguments.type != '{' || !arguments.object.empty()) { fail(am::CommandOutcome::Invalid, "proposal"); return; }
            if (p->second.revision != c.revision) { c.proposals.erase(p); fail(am::CommandOutcome::Conflict, "proposal"); return; }
        }
        if (!inv.expected_revision.empty() && inv.expected_revision != c.revision) { c.proposals.erase(inv.proposal); fail(am::CommandOutcome::Conflict, "expected_revision"); return; }
        if (!inv.proposal.empty()) { arguments = Json::parse(c.proposals.at(inv.proposal).arguments); c.proposals.erase(inv.proposal); }
        if ((!apply || cls == am::CommandClass::Propose) && c.proposals.size() >= static_cast<size_t>(bounds.pending_proposals)) { fail(am::CommandOutcome::Exhausted, "bound:pending_proposals"); return; }
        call.before = c.revision; call.epoch = c.epoch;
        // The generated Invocation retains the argument span verbatim, including
        // a proposal's captured span. Binding glue decodes only for the app.
        auto callback_input = inv; callback_input.arguments = arguments.raw;
        callback_input.proposal.clear();
        if (!call.person && cls == am::CommandClass::Propose) callback_input.mode = am::InvokeMode::Propose;
        call.body = am::to_json(callback_input);
        event(OA_APPMODEL_COMMAND, c.handle, h, call.request, call.callback, call.body);
    }
    void invoke(uint64_t request, const std::string& method, const am::Invocation& inv, uint64_t parent = 0, bool by_person = false) {
        am::CommandResult refusal; auto c = resolve(inv.context, refusal);
        if (!c) { reply(request, am::to_json(refusal), detail_of(refusal.reason, inv.context)); return; }
        if (parent && (!calls.count(parent) || calls.at(parent).context != c || c->running != parent || calls.at(parent).epoch != c->epoch)) throw Invalid{"call"};
        if (inv.mode == am::InvokeMode::Propose && !inv.proposal.empty()) { reply(request, am::to_json(result(am::CommandOutcome::Invalid, "proposal", c->revision))); return; }
        // by_person is part of the call, as arguments are (FAC-M9).
        std::string fingerprint = impl::joined({impl::quote(method), impl::quote(std::string(am::wire_name(inv.mode))), impl::quote(inv.proposal), impl::quote(inv.arguments), by_person ? "true" : "false"});
        if (!inv.idempotency_key.empty()) {
            auto p = c->keys.find(inv.idempotency_key);
            if (p != c->keys.end()) {
                if (p->second.fingerprint != fingerprint) reply(request, am::to_json(result(am::CommandOutcome::Invalid, "idempotency_key", c->revision)));
                else if (p->second.fault) event(OA_APPMODEL_FAULT,0,0,request);
                else if (p->second.answer) reply(request, am::to_json(*p->second.answer), p->second.detail);
                else p->second.waiting.push_back(request);
                return;
            }
        }
        if (c->in_flight >= static_cast<size_t>(bounds.calls_in_flight)) { reply(request, am::to_json(result(am::CommandOutcome::Exhausted, "bound:calls_in_flight", c->revision))); return; }
        if (!inv.idempotency_key.empty()) {
            c->keys.emplace(inv.idempotency_key, Key{fingerprint, {}, {}}); c->key_order.push_back(inv.idempotency_key);
            while (c->key_order.size() > 1024) { c->keys.erase(c->key_order.front()); c->key_order.pop_front(); }
        }
        auto h = next_id++;
        Call call{}; call.handle = h; call.request = request; call.context = c; call.method = method;
        call.invocation = inv; call.key = inv.idempotency_key; call.fingerprint = fingerprint; call.by_person = by_person;
        if (auto entry = commands.find(method); entry != commands.end()) { call.spec = entry->second.first; call.callback = entry->second.second; }
        call.outer = parent;
        calls.emplace(h, std::move(call)); ++c->in_flight;
        if (parent) { c->running = 0; c->queue.push_front(h); } else c->queue.push_back(h);
        start(*c);
    }
    void undo(uint64_t request, const am::UndoRequest& input) {
        // Reuse the same admission/key/serial owner, then select the undo
        // callback before the queued request may begin.
        am::CommandResult refusal; auto c = resolve(input.context, refusal);
        if (!c) { reply(request, am::to_json(refusal), detail_of(refusal.reason, input.context)); return; }
        auto fingerprint = impl::joined({impl::quote("app_undo"), impl::quote(input.undo_group)});
        if (!input.idempotency_key.empty()) {
            auto p = c->keys.find(input.idempotency_key);
            if (p != c->keys.end()) {
                if (p->second.fingerprint != fingerprint) reply(request, am::to_json(result(am::CommandOutcome::Invalid, "idempotency_key", c->revision)));
                else if (p->second.fault) event(OA_APPMODEL_FAULT,0,0,request);
                else if (p->second.answer) reply(request, am::to_json(*p->second.answer), p->second.detail);
                else p->second.waiting.push_back(request);
                return;
            }
        }
        if (c->in_flight >= static_cast<size_t>(bounds.calls_in_flight)) { reply(request, am::to_json(result(am::CommandOutcome::Exhausted, "bound:calls_in_flight", c->revision))); return; }
        if (!input.idempotency_key.empty()) c->keys.emplace(input.idempotency_key, Key{fingerprint, {}, {}});
        auto h = next_id++; Call call{}; call.handle = h; call.request = request; call.context = c;
        call.method = "app_undo"; call.kind = OA_APPMODEL_UNDO; call.body = am::to_json(input);
        call.invocation.context = input.context; call.key = input.idempotency_key;
        calls.emplace(h, std::move(call)); ++c->in_flight; c->queue.push_back(h); start(*c);
    }
    void reveal(uint64_t request, const am::Reveal& input) {
        am::CommandResult refusal; auto c = resolve(input.context, refusal);
        if (!c) { reply(request, am::to_json(refusal), detail_of(refusal.reason, input.context)); return; }
        auto fail = [&](am::CommandOutcome word, const std::string& reason) { reply(request, am::to_json(result(word, reason, c->revision))); };
        if (input.entities.empty() || input.entities.size() > 256) { fail(am::CommandOutcome::Invalid, "entities"); return; }
        if (c->in_flight >= static_cast<size_t>(bounds.calls_in_flight)) { fail(am::CommandOutcome::Exhausted, "bound:calls_in_flight"); return; }
        for (const auto& entity : input.entities) if (!c->entities.count(entity)) { fail(am::CommandOutcome::NotFound, "entity"); return; }
        auto h = next_id++; Call call{}; call.handle = h; call.request = request; call.context = c;
        call.method = "app_reveal"; call.kind = OA_APPMODEL_REVEAL; call.body = am::to_json(input);
        call.spec.class_ = am::CommandClass::Reveal; call.invocation.context = input.context;
        calls.emplace(h, std::move(call)); ++c->in_flight; c->queue.push_back(h); start(*c);
    }
};

namespace abstraction::facade::appmodel::core {
void retain_session(oa_appmodel* m) { if (!m) throw Invalid{"model"}; std::lock_guard<std::mutex> lock(m->mutex); ++m->sessions; }
void release_session(oa_appmodel* m) { std::lock_guard<std::mutex> lock(m->mutex); --m->sessions; }
}

namespace {
template<class F> oa_appmodel_status guarded(oa_appmodel* m, oa_appmodel_error* error, F body) {
    if (error) *error = {nullptr, 0};
    if (!m) return OA_APPMODEL_INVALID;
    try {
        std::lock_guard<std::mutex> lock(m->mutex);
        struct Settle { oa_appmodel* m; ~Settle() { m->signal(); } } settle{m};
        return body();
    }
    catch (const am::Refusal& e) { if (error) *error = {e.word, e.offset}; return OA_APPMODEL_INVALID; }
    catch (const native::Refusal& e) { if (error) *error = {e.word, e.offset}; return OA_APPMODEL_INVALID; }
    catch (const Invalid& e) { if (error) *error = {e.word, 0}; return OA_APPMODEL_INVALID; }
    catch (...) { return OA_APPMODEL_INTERNAL; }
}
oa_appmodel_status copy(const std::string& value, oa_appmodel_buffer* out) {
    if (!out) return OA_APPMODEL_INVALID;
    out->size = value.size();
    if (out->capacity < value.size()) return OA_APPMODEL_BUFFER;
    if (!out->data && !value.empty()) return OA_APPMODEL_INVALID;
    std::copy(value.begin(), value.end(), out->data); return OA_APPMODEL_OK;
}
}

namespace abstraction::facade::appmodel::core {
void mark_person(oa_appmodel* m,uint64_t request) { std::lock_guard<std::mutex> lock(m->mutex);m->person_requests.insert(request);while(m->person_requests.size()>1024)m->person_requests.erase(m->person_requests.begin()); }
std::string take_detail(oa_appmodel* m,uint64_t request) { std::lock_guard<std::mutex> lock(m->mutex);auto p=m->details.find(request);if(p==m->details.end())return {};auto d=std::move(p->second);m->details.erase(p);return d; }
bool has_command(oa_appmodel* m,std::string_view name) { if(!m)return false;std::lock_guard<std::mutex> lock(m->mutex);return m->commands.count(std::string(name))!=0; }
oa_appmodel_status retain_callback(oa_appmodel* m,uint64_t token) {
    return guarded(m,nullptr,[&]{if(!token)return OA_APPMODEL_INVALID;++m->callback_owners[token];return OA_APPMODEL_OK;});
}
oa_appmodel_status retire_callback(oa_appmodel* m,uint64_t token) {
    return guarded(m,nullptr,[&]{auto p=m->callback_owners.find(token);if(!token || p==m->callback_owners.end())return OA_APPMODEL_INVALID;
        if(!--p->second){m->callback_owners.erase(p);m->retired_callbacks.insert(token);}m->release_callbacks();return OA_APPMODEL_OK;});
}
oa_appmodel_status submit_activation(oa_appmodel* m,uint64_t request,uint64_t callback,std::string_view payload,oa_appmodel_error* error) {
    return guarded(m,error,[&]{if(!request || !m->callback_owners.count(callback))return OA_APPMODEL_INVALID;
        if(m->closed)return OA_APPMODEL_CLOSED;if(m->requests.size()>=1024 || m->requests.count(request))return OA_APPMODEL_BUSY;
        Call call{};call.handle=m->next_id++;call.request=request;call.kind=OA_APPMODEL_ACTIVATE;call.callback=callback;call.body=std::string(payload);
        auto h=call.handle;m->calls.emplace(h,std::move(call));m->requests.insert(request);m->event(OA_APPMODEL_ACTIVATE,0,h,request,callback,std::string(payload));return OA_APPMODEL_OK;});
}
}
extern "C" {
uint32_t oa_appmodel_abi_version(void) { return 3; }
oa_appmodel_status oa_appmodel_default_bounds(oa_appmodel_buffer* out) {
    try { return copy(am::to_json(am::ContextBounds{262144, 65536, 256, 16, 16}), out); }
    catch (...) { return OA_APPMODEL_INTERNAL; }
}
uint64_t oa_appmodel_request_id(oa_appmodel* m) {
    if (!m) return 0;
    try { std::lock_guard<std::mutex> lock(m->mutex); return m->next_id++; }
    catch (...) { return 0; }
}
uint64_t oa_appmodel_pending(oa_appmodel* m) {
    if (!m) return 0;
    try { std::lock_guard<std::mutex> lock(m->mutex); return m->owned_work(); }
    catch (...) { return UINT64_MAX; }
}
oa_appmodel_status oa_appmodel_create(oa_appmodel_bytes instance, oa_appmodel_bytes bounds,
                                     oa_appmodel_bytes extensions, oa_appmodel** out, oa_appmodel_error* error) {
    if (!out) return OA_APPMODEL_INVALID;
    *out = nullptr;
    try {
    auto m = std::make_unique<oa_appmodel>();
    auto status = guarded(m.get(), error, [&] {
        m->instance = bytes(instance); if (m->instance.empty() || m->instance.size() > 128) throw Invalid{"instance"};
        m->bounds = am::from_json<am::ContextBounds>(bytes(bounds));
        const auto& b = m->bounds;
        if (b.snapshot_bytes < 4096 || b.snapshot_bytes > 262144 || b.change_bytes < 1024 || b.change_bytes > 262144
            || b.retained_revisions < 16 || b.retained_revisions > 65536 || b.pending_proposals < 1 || b.pending_proposals > 64
            || b.calls_in_flight < 1 || b.calls_in_flight > 64) throw Invalid{"bounds"};
        auto list = Json::parse(bytes(extensions)); if (list.type != '[') throw Invalid{"extensions"};
        for (const auto& e : list.array) {
            if (e.type != '"') throw Invalid{"extensions"};
            auto s = e.text();
            if (s == "proposal" || s == "undo" || s == "async" || s == "collection_delta" || s == "by_person") m->extensions.push_back(s);
        }
        return OA_APPMODEL_OK;
    });
    if (status == OA_APPMODEL_OK) *out = m.release(); return status;
    } catch (...) { return OA_APPMODEL_INTERNAL; }
}
oa_appmodel_status oa_appmodel_destroy(oa_appmodel* model) {
    if (!model) return OA_APPMODEL_OK;
    try {
        { std::lock_guard<std::mutex> lock(model->mutex);
          if (model->sessions || !model->calls.empty() || !model->waits.empty() || model->owned_work()) return OA_APPMODEL_BUSY;
          model->stopping = true; model->timer_wake.notify_one(); }
        if (model->timer.joinable()) model->timer.join();
        delete model; return OA_APPMODEL_OK;
    } catch (...) { return OA_APPMODEL_INTERNAL; }
}
oa_appmodel_status oa_appmodel_kind(oa_appmodel* m, oa_appmodel_bytes record, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto kind = am::from_json<am::Kind>(bytes(record));
        if (!name_ok(kind.name) || m->kinds.count(kind.name) || m->kinds.size() >= 64) throw Invalid{"kind"};
        supported_schema(kind.schema);
        std::set<std::string> fields;
        for (const auto& field : kind.fields) if (field.name.empty() || !fields.insert(field.name).second) throw Invalid{"fields"};
        m->kinds.emplace(kind.name, kind); m->event(OA_APPMODEL_TOOLS); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_command(oa_appmodel* m, oa_appmodel_bytes record, uint64_t callback, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto body=bytes(record); Json declaration;
        try {declaration=Json::parse(body);} catch(...) {am::from_json<am::CommandSpec>(body);throw;}
        auto name=declaration.get("name");if(name && name->type=='"')m->command_name(name->text());
        am::CommandSpec spec;
        try {spec=am::from_json<am::CommandSpec>(body);}catch(const am::Refusal& e){if(std::string(e.word)=="bad_enum")throw Invalid{"class"};throw;}
        m->command_name(spec.name);
        for (const auto& target : spec.targets) if (!m->kinds.count(target)) throw Invalid{"targets"};
        auto cls = spec.class_;
        if (spec.proposable && (!m->extension("proposal") || cls == am::CommandClass::Read || cls == am::CommandClass::Reveal || cls == am::CommandClass::Propose)) throw Invalid{"proposable"};
        if (spec.undoable && cls != am::CommandClass::Edit) throw Invalid{"undoable"};
        if (spec.long_running && (!m->extension("async") || (cls != am::CommandClass::Commit && cls != am::CommandClass::Spend && cls != am::CommandClass::Send))) throw Invalid{"long_running"};
        if (spec.title.empty() || spec.title.size() > 256 || spec.description.size() > 4096) throw Invalid{"title"};
        supported_schema(spec.input_schema); supported_schema(spec.output_schema);
        m->commands.emplace(spec.name, std::make_pair(spec, callback)); m->event(OA_APPMODEL_TOOLS); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_declaration_prefix(oa_appmodel* m,oa_appmodel_bytes name,oa_appmodel_bytes cls,oa_appmodel_error* error) {
    return guarded(m,error,[&]{m->command_name(bytes(name));if(!am::parse_command_class(bytes(cls)))throw Invalid{"class"};return OA_APPMODEL_OK;});
}
oa_appmodel_status oa_appmodel_withdraw_kind(oa_appmodel* m, oa_appmodel_bytes name, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto key = bytes(name); if (!m->kinds.count(key)) throw Invalid{"kind"};
        for (const auto& p : m->commands) if (p.first.substr(0, p.first.find('.')) == key || std::find(p.second.first.targets.begin(), p.second.first.targets.end(), key) != p.second.first.targets.end()) throw Invalid{"kind"};
        for (const auto& p : m->contexts) if (!p.second->closed) for (const auto& e : p.second->entities) if (e.second.kind == key) throw Invalid{"kind"};
        m->kinds.erase(key); m->event(OA_APPMODEL_TOOLS); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_withdraw_command(oa_appmodel* m, oa_appmodel_bytes name, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto key = bytes(name); auto p = m->commands.find(key); if (p == m->commands.end()) throw Invalid{"command"};
        m->retired_callbacks.insert(p->second.second); m->commands.erase(p);
        for (auto& c : m->contexts) {
            bool changed = false;
            for (auto i = c.second->proposals.begin(); i != c.second->proposals.end();) {
                if (i->second.command == key) { i = c.second->proposals.erase(i); changed = true; } else ++i;
            }
            if (changed) m->event(OA_APPMODEL_PROPOSALS, c.first);
        }
        m->release_callbacks(); m->event(OA_APPMODEL_TOOLS); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_context_open(oa_appmodel* m, oa_appmodel_bytes name, oa_appmodel_bytes title,
    oa_appmodel_projection projection, oa_appmodel_context* out, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        if (!out) throw Invalid{"context"};
        auto c = std::make_shared<Context>(); c->name = bytes(name); c->title = bytes(title);
        size_t count = 0; for (const auto& p : m->contexts) if (!p.second->closed) ++count;
        if (c->name.empty() || c->name.size() > 64 || c->title.size() > 256 || count >= 32
            || (m->names.count(c->name) && !m->contexts.at(m->names.at(c->name))->closed)) throw Invalid{"context"};
        c->handle = m->next_id++; c->epoch = m->id("e"); m->project(*c, projection, true);
        m->contexts.emplace(c->handle, c); m->names[c->name] = c->handle; m->touch(c->handle);
        *out = c->handle; m->event(OA_APPMODEL_CONTEXTS); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_context_ref(oa_appmodel* m, oa_appmodel_context h, oa_appmodel_buffer* out, oa_appmodel_error* error) {
    return guarded(m, error, [&] { return copy(am::to_json(m->ref(*m->context(h))), out); });
}
oa_appmodel_status oa_appmodel_context_entry(oa_appmodel* m, oa_appmodel_context h, oa_appmodel_buffer* out, oa_appmodel_error* error) {
    return guarded(m, error, [&] { auto c = m->context(h); return copy(am::to_json(am::ContextEntry{m->ref(*c), c->title, c->revision}), out); });
}
oa_appmodel_status oa_appmodel_proposal_at(oa_appmodel* m, oa_appmodel_context h, size_t index, oa_appmodel_buffer* command,
    oa_appmodel_buffer* invocation, oa_appmodel_buffer* answer, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto c = m->context(h); std::vector<std::pair<std::string, Proposal>> rows(c->proposals.begin(), c->proposals.end());
        std::sort(rows.begin(), rows.end(), [](const auto& a, const auto& b) { return a.second.order < b.second.order; });
        if (index >= rows.size()) return OA_APPMODEL_EMPTY;
        const auto& p = rows[index]; am::Invocation input{m->ref(*c), p.second.arguments, am::InvokeMode::Propose, p.second.revision, "", ""};
        auto out = result(am::CommandOutcome::Proposed, "", p.second.revision); out.proposal = p.first; out.summary = p.second.summary;
        auto a = copy(p.second.command, command), b = copy(am::to_json(input), invocation), d = copy(am::to_json(out), answer);
        return a != OA_APPMODEL_OK ? a : b != OA_APPMODEL_OK ? b : d;
    });
}
oa_appmodel_status oa_appmodel_apply_proposal(oa_appmodel* m, oa_appmodel_context h, uint64_t request, oa_appmodel_bytes proposal, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto c = m->context(h); auto p = c->proposals.find(bytes(proposal));
        if (m->requests.size() >= 1024 || m->requests.count(request)) return OA_APPMODEL_BUSY;
        if (p == c->proposals.end()) return OA_APPMODEL_NOT_FOUND;
        auto command = m->commands.find(p->second.command); if (command == m->commands.end()) return OA_APPMODEL_NOT_FOUND;
        if (c->in_flight >= static_cast<size_t>(m->bounds.calls_in_flight)) return OA_APPMODEL_BUSY;
        auto token = m->next_id++; Call call{}; call.handle = token; call.request = request; call.context = c; call.person = true;
        call.method = p->second.command; call.spec = command->second.first; call.callback = command->second.second;
        call.invocation = {m->ref(*c), p->second.arguments, am::InvokeMode::Apply, c->revision, "", ""};
        c->proposals.erase(p); m->event(OA_APPMODEL_PROPOSALS, h); m->requests.insert(request);
        m->calls.emplace(token, std::move(call)); ++c->in_flight; c->queue.push_back(token); m->start(*c); return OA_APPMODEL_OK;
    });
}
static oa_appmodel_status commit_projection(oa_appmodel* m, oa_appmodel_context h, oa_appmodel_call call,
    oa_appmodel_projection projection, oa_appmodel_buffer* patch, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto c = call && m->calls.count(call) ? m->calls.at(call).context : m->context(h);
        if (c->handle != h) throw Invalid{"call"};
        if (call && (!m->calls.count(call) || m->calls.at(call).context != c)) throw Invalid{"call"};
        if (call && (m->calls.at(call).epoch != c->epoch || (m->names.count(c->name) && m->names.at(c->name) != c->handle))) throw Invalid{"stale"};
        return m->project(*c, projection, false, call, patch);
    });
}
oa_appmodel_status oa_appmodel_commit(oa_appmodel* m,oa_appmodel_context h,oa_appmodel_call call,oa_appmodel_projection projection,oa_appmodel_error* error) {
    return commit_projection(m,h,call,projection,nullptr,error);
}
oa_appmodel_status oa_appmodel_commit_patch(oa_appmodel* m,oa_appmodel_context h,oa_appmodel_call call,oa_appmodel_projection projection,oa_appmodel_buffer* patch,oa_appmodel_error* error) {
    if(!patch)return OA_APPMODEL_INVALID;return commit_projection(m,h,call,projection,patch,error);
}
oa_appmodel_status oa_appmodel_replace(oa_appmodel* m, oa_appmodel_context h, oa_appmodel_projection projection, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto c = m->context(h); auto replacement = *c;
        replacement.epoch = m->id("e"); m->project(replacement, projection, true);
        m->release(*c); c->epoch = replacement.epoch; c->revision = replacement.revision;
        c->projection = std::move(replacement.projection); c->entities = std::move(replacement.entities); c->collections = std::move(replacement.collections);
        c->history.clear(); c->proposals.clear(); c->keys.clear(); c->key_order.clear();
        m->event(OA_APPMODEL_UPDATED, h); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_select(oa_appmodel* m, oa_appmodel_context h, oa_appmodel_bytes record, oa_appmodel_error* error) {
    return guarded(m, error, [&] { auto selection = am::from_json<am::Selection>(bytes(record)); m->context(h)->selections[selection.view] = selection; return OA_APPMODEL_OK; });
}
oa_appmodel_status oa_appmodel_set_selections(oa_appmodel* m, oa_appmodel_context h, oa_appmodel_call call, oa_appmodel_bytes record, oa_appmodel_error* error) {
    return guarded(m, error, [&] { auto c=m->context(h); if(c->closed) throw Invalid{"context"};
        if(call && (!m->calls.count(call) || m->calls.at(call).context!=c)) throw Invalid{"call"};
        if(call && (m->calls.at(call).epoch!=c->epoch || (m->names.count(c->name) && m->names.at(c->name)!=h))) throw Invalid{"stale"};
        std::map<std::string,am::Selection> views;
        for(auto& selection:records<am::Selection>(bytes(record))) views[selection.view]=std::move(selection);
        c->selections=std::move(views); return OA_APPMODEL_OK; });
}
oa_appmodel_status oa_appmodel_context_close(oa_appmodel* m, oa_appmodel_context h, oa_appmodel_error* error) {
    return guarded(m, error, [&] { m->close_context(*m->context(h)); return OA_APPMODEL_OK; });
}
oa_appmodel_status oa_appmodel_context_close_cause(oa_appmodel* m, oa_appmodel_context h, oa_appmodel_bytes cause, oa_appmodel_error* error) {
    return guarded(m, error, [&] { auto record = impl::application_cause(bytes(cause));
        if (!record) throw Invalid{"cause"};
        auto c = m->context(h); if (c->closed) throw Invalid{"context"};
        if (app_reason(record->reason)) m->causes.push_back({c->name, c->epoch, record->reason, cause_detail(record->reason, record->detail)});
        if (m->causes.size() > 64) m->causes.pop_front();
        m->close_context(*c); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_call_by_person(oa_appmodel* m, oa_appmodel_call h, int* by_person, oa_appmodel_error* error) { return guarded(m, error, [&] {
    auto p = m->calls.find(h); if (!by_person || p == m->calls.end()) throw Invalid{"call"}; *by_person = p->second.by_person; return OA_APPMODEL_OK; }); }
oa_appmodel_status oa_appmodel_context_release(oa_appmodel* m, oa_appmodel_context h, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto c = m->context(h); if (!c->closed) return OA_APPMODEL_BUSY;
        auto p = m->names.find(c->name); if (p != m->names.end() && p->second == h) m->names.erase(p);
        m->recent.erase(std::remove(m->recent.begin(), m->recent.end(), h), m->recent.end());
        m->contexts.erase(h); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_submit(oa_appmodel* m, uint64_t request, oa_appmodel_bytes method_bytes, oa_appmodel_bytes record, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto method = bytes(method_bytes), body = bytes(record); const bool by_person = m->person_requests.erase(request) > 0;
        if (m->requests.size() >= 1024 || m->requests.count(request)) return OA_APPMODEL_BUSY;
        const bool binding = method == "app_describe" || method == "app_contexts" || method == "app_read" || method == "app_changes" || method == "app_reveal" || method == "app_undo" || method == "app_job";
        if (!binding && !m->commands.count(method)) return OA_APPMODEL_NOT_FOUND;
        m->requests.insert(request);
        try {
        if (method == "app_describe") {
            empty_record(body);
            am::DescriptionResult out;
            out.outcome = m->closed ? am::ReadingOutcome::Unavailable : am::ReadingOutcome::Page;
            if (m->closed) out.reason = "closed";
            else {
                am::Description description; description.version = "appmodel@1"; description.bounds = m->bounds; description.extensions = m->extensions;
                for (const auto& p : m->kinds) description.kinds.push_back(p.second);
                for (const auto& p : m->commands) description.commands.push_back(p.second.first);
                if (am::to_json(description).size() > 262144) throw Invalid{"description"}; out.description = description;
            }
            m->reply(request, am::to_json(out));
        } else if (method == "app_contexts") {
            empty_record(body);
            am::ContextPage out; out.outcome = m->closed ? am::ReadingOutcome::Unavailable : am::ReadingOutcome::Page;
            if (m->closed) out.reason = "closed";
            else for (auto i = m->recent.rbegin(); i != m->recent.rend() && out.contexts.size() < 32; ++i) {
                auto c = m->contexts.at(*i); if (!c->closed) out.contexts.push_back({m->ref(*c), c->title, c->revision});
            }
            m->reply(request, am::to_json(out));
        } else if (method == "app_read") m->read(request, am::from_json<am::ReadRequest>(body));
        else if (method == "app_changes") m->read_changes(request, am::from_json<am::ChangesRequest>(body));
        else if (method == "app_reveal") m->reveal(request, am::from_json<am::Reveal>(body));
        else if (method == "app_undo") m->undo(request, am::from_json<am::UndoRequest>(body));
        else if (method == "app_job") {
            auto input = am::from_json<am::JobRequest>(body);
            auto answer = result(am::CommandOutcome::NotFound, "job");
            if (input.instance != m->instance) answer = result(am::CommandOutcome::Stale, "instance");
            else if (m->closed) answer = result(am::CommandOutcome::Unavailable, "closed");
            else for (const auto& p : m->jobs) if (p.second.id == input.job && p.second.accepted) {
                const auto& job = p.second;
                answer = result(job.state, job.reason, job.context && !job.context->closed && job.context->epoch == job.epoch ? job.context->revision : "");
                answer.job = job.id; answer.effects = job.state == am::CommandOutcome::Applied ? job.effects : ""; break;
            }
            m->reply(request, am::to_json(answer));
        } else if (m->commands.count(method)) m->invoke(request, method, am::from_json<am::Invocation>(body), 0, by_person);
        } catch (const am::Refusal& e) { m->invalid_reply(request, method, e.word); }
        catch (...) { m->requests.erase(request); throw; }
        return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_resource(oa_appmodel* m, uint64_t request, oa_appmodel_bytes name, oa_appmodel_bytes entity, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        if (m->requests.size() >= 1024 || m->requests.count(request)) return OA_APPMODEL_BUSY;
        auto context_name = bytes(name), entity_id = bytes(entity); auto p = m->names.find(context_name);
        am::ReadRequest input; input.limit = 1024;
        input.context = {m->instance, context_name, "missing"};
        if (p != m->names.end()) input.context = m->ref(*m->contexts.at(p->second));
        if (!entity_id.empty()) input.entities.push_back(entity_id);
        m->requests.insert(request); m->read(request, input); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_submit_from_call(oa_appmodel* m, oa_appmodel_call parent, uint64_t request,
    oa_appmodel_bytes method, oa_appmodel_bytes record, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto name = bytes(method);
        if (!m->commands.count(name)) return OA_APPMODEL_NOT_FOUND;
        if (m->requests.size() >= 1024 || m->requests.count(request)) return OA_APPMODEL_BUSY;
        auto input = am::from_json<am::Invocation>(bytes(record));
        m->requests.insert(request);
        try { m->invoke(request, name, input, parent); }
        catch (...) { m->requests.erase(request); throw; }
        return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_next(oa_appmodel* m, oa_appmodel_event* event, oa_appmodel_buffer* out, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        if (!event || !out) return OA_APPMODEL_INVALID;
        m->flush_waits();
        if (m->events.empty()) return OA_APPMODEL_EMPTY;
        auto status = copy(m->events.front().body, out);
        if (status == OA_APPMODEL_OK) {
            *event = m->events.front().meta;
            if (event->kind == OA_APPMODEL_REPLY || event->kind == OA_APPMODEL_FAULT) m->requests.erase(event->request);
            if (event->call && m->calls.count(event->call)) m->calls.at(event->call).issued=true;
            m->events.pop_front();
        }
        return status;
    });
}
oa_appmodel_status oa_appmodel_wait_handle(oa_appmodel* m, uint64_t* handle) {
    if (handle) *handle = 0;
    return guarded(m, nullptr, [&] {
        if (!handle) return OA_APPMODEL_INVALID;
        *handle = m->ready.native(); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_complete(oa_appmodel* m, oa_appmodel_call h, const oa_appmodel_completion* completion, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        if (!completion || !m->calls.count(h) || m->calls.at(h).kind == OA_APPMODEL_ACTIVATE) throw Invalid{"call"};
        auto& call = m->calls.at(h); auto c = call.context;
        if (c->running != h) throw Invalid{"call"};
        if (c->closed || call.epoch != c->epoch || (m->names.count(c->name) && m->names.at(c->name) != c->handle)) {
            if (completion->undo) m->event(OA_APPMODEL_RELEASE, c->handle, 0, 0, completion->undo);
            if (call.kind == OA_APPMODEL_UNDO) m->event(OA_APPMODEL_RELEASE, c->handle, 0, 0, call.callback);
            auto answer = c->closed ? m->closed_answer(c->name, call.epoch) : result(am::CommandOutcome::Stale, "epoch"); auto ref = m->ref(*c); ref.epoch = call.epoch;
            m->settle(h, answer, false, m->detail_of(answer.reason, ref)); return OA_APPMODEL_OK;
        }
        auto outcome = bytes(completion->outcome), reason = bytes(completion->reason);
        auto summary = bytes(completion->summary), effects = bytes(completion->effects), detail = bytes(completion->detail);
        try { m->project(*c, completion->projection, false, h); }
        catch (...) { outcome = "unknown"; reason = "internal"; }
        am::CommandResult answer; std::string cause;
        if (!call.revisions.empty() && (!outcome.empty() || call.spec.class_ == am::CommandClass::Read || call.spec.class_ == am::CommandClass::Reveal
            || (!call.person && (call.invocation.mode == am::InvokeMode::Propose || call.spec.class_ == am::CommandClass::Propose))
            || (!call.person && call.spec.undoable && !completion->undo))) { outcome = "unknown"; reason = "internal"; }
        if (!outcome.empty()) {
            // An application's unknown keeps its own app: cause (FAC-M11).
            if (outcome != "invalid" && outcome != "not_found" && outcome != "conflict" && outcome != "unsupported" && outcome != "exhausted"
                && !(call.kind == OA_APPMODEL_REVEAL && outcome == "unavailable") && !(outcome == "unknown" && app_reason(reason))) { outcome = "unknown"; reason = "internal"; }
            answer = result(*am::parse_command_outcome(outcome), reason, c->revision); cause = cause_detail(reason, detail);
        } else if (call.kind == OA_APPMODEL_COMMAND && !call.person && (call.invocation.mode == am::InvokeMode::Propose || call.spec.class_ == am::CommandClass::Propose)) {
            if (summary.empty() || summary.size() > 1024) answer = result(am::CommandOutcome::Unknown, "internal", c->revision);
            else {
                auto proposal = m->id("p"); auto invocation = am::from_json<am::Invocation>(call.body);
                c->proposals.emplace(proposal, Proposal{call.method, invocation.arguments, call.before, summary, m->next_id});
                answer = result(am::CommandOutcome::Proposed, "", call.before); answer.proposal = proposal; answer.summary = summary;
                m->event(OA_APPMODEL_PROPOSALS, c->handle, 0, 0, call.callback, am::to_json(answer));
            }
        } else if (completion->job) {
            auto job = m->jobs.find(completion->job);
            if (!call.spec.long_running || job == m->jobs.end() || job->second.context != c) answer = result(am::CommandOutcome::Unknown, "internal", c->revision);
            else { job->second.accepted = true; answer = result(am::CommandOutcome::Accepted, "", c->revision); answer.job = job->second.id; }
        } else {
            if (effects.empty()) effects = "{}";
            bool valid = false;
            try { auto value = Json::parse(effects); valid = value.type == '{' && (call.kind != OA_APPMODEL_COMMAND || impl::schema_ok(Json::parse(call.spec.output_schema), value)); }
            catch (...) {}
            if (!valid) answer = result(am::CommandOutcome::Unknown, "internal", c->revision);
            else {
                answer = result(am::CommandOutcome::Applied, "", c->revision); answer.effects = effects;
                if (!call.person && !call.revisions.empty() && call.spec.undoable && completion->undo && c->epoch == call.epoch) {
                    answer.undo_group = m->id("g"); c->groups.emplace(answer.undo_group, Group{completion->undo, call.revisions, call.paths});
                }
            }
        }
        if (am::to_json(answer).size() > 262144) {
            if (!answer.undo_group.empty()) c->groups.erase(answer.undo_group);
            if (!answer.proposal.empty()) c->proposals.erase(answer.proposal);
            answer = result(am::CommandOutcome::Unknown, "internal", c->revision);
        }
        if (completion->undo && answer.undo_group.empty()) m->event(OA_APPMODEL_RELEASE, c->handle, 0, 0, completion->undo);
        if (call.kind == OA_APPMODEL_UNDO) m->event(OA_APPMODEL_RELEASE, c->handle, 0, 0, call.callback);
        m->settle(h, answer, false, answer.reason == reason ? cause : std::string()); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_complete_activation(oa_appmodel* m, oa_appmodel_call h, oa_appmodel_bytes record, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto p = m->calls.find(h); if (p == m->calls.end() || p->second.kind != OA_APPMODEL_ACTIVATE) throw Invalid{"call"};
        auto answer = native::from_json<native::HostActivationResult>(bytes(record));
        if (answer.outcome == native::HostActivationOutcome::Applied && !answer.reason.empty()) throw Invalid{"reason"};
        m->reply(p->second.request, native::to_json(answer)); m->calls.erase(p); m->release_callbacks(); return OA_APPMODEL_OK;
    });
}

oa_appmodel_status oa_appmodel_callback_fault(oa_appmodel* m,oa_appmodel_call h,oa_appmodel_error* error) {
    return guarded(m,error,[&]{auto p=m->calls.find(h);if(p==m->calls.end() || !p->second.issued)throw Invalid{"call"};
        auto call=p->second;auto c=call.context;
        if(c && call.kind!=OA_APPMODEL_READ && c->running!=h)return OA_APPMODEL_BUSY;
        if(call.kind==OA_APPMODEL_ACTIVATE || call.kind==OA_APPMODEL_READ){m->event(OA_APPMODEL_FAULT,0,0,call.request);m->calls.erase(p);
            if(c){if(c->in_flight)--c->in_flight;m->retire_context(*c);}m->release_callbacks();}
        else {if(call.kind==OA_APPMODEL_UNDO)m->event(OA_APPMODEL_RELEASE,c->handle,0,0,call.callback);
            m->settle(h,result(am::CommandOutcome::Unknown,"internal",c->revision),true);}return OA_APPMODEL_OK;});
}
oa_appmodel_status oa_appmodel_complete_read(oa_appmodel* m, oa_appmodel_call h, oa_appmodel_projection projection, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto p = m->calls.find(h); if (p == m->calls.end() || p->second.kind != OA_APPMODEL_READ) throw Invalid{"call"};
        auto input = am::from_json<am::ReadRequest>(p->second.body); am::ContextSnapshot answer;
        try {
            std::map<std::string, am::Entity> live;
            for (const auto& e : records<am::Entity>(bytes(projection.entities))) if (!live.emplace(e.id, e).second) throw Invalid{"entity"};
            answer = m->snapshot(input, true, false, &live);
        } catch (...) { answer.context = input.context; answer.outcome = am::ReadingOutcome::Unavailable; answer.reason = "internal"; }
        auto c = p->second.context; m->reply_reading(p->second.request, answer); --c->in_flight; m->calls.erase(p); m->retire_context(*c); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_refuse_read(oa_appmodel* m, oa_appmodel_call h, oa_appmodel_bytes refusal, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto p = m->calls.find(h); if (p == m->calls.end() || p->second.kind != OA_APPMODEL_READ) throw Invalid{"call"};
        auto supplied = am::from_json<am::ContextSnapshot>(bytes(refusal));
        if ((supplied.outcome != am::ReadingOutcome::Unavailable && supplied.outcome != am::ReadingOutcome::Exhausted)
            || !supplied.entities.empty() || !supplied.collections.empty() || !supplied.selections.empty() || !supplied.cursor.empty()) throw Invalid{"refusal"};
        auto answer = m->snapshot(am::from_json<am::ReadRequest>(p->second.body), true, true);
        if (answer.outcome == am::ReadingOutcome::Page) { answer.outcome = supplied.outcome; answer.reason = supplied.reason; }
        auto c = p->second.context; m->reply_reading(p->second.request, answer); --c->in_flight; m->calls.erase(p); m->retire_context(*c); return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_job_start(oa_appmodel* m, oa_appmodel_context context, uint64_t* handle, oa_appmodel_buffer* out, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        if (!handle || !out) throw Invalid{"job"};
        auto c = m->context(context); auto id = "j" + std::to_string(m->next_id);
        auto status = copy(id, out); if (status != OA_APPMODEL_OK) return status;
        auto h = m->next_id++; Job job{}; job.handle = h; job.id = id; job.context = c; job.epoch = c->epoch;
        m->jobs.emplace(h, std::move(job)); *handle = h; return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_job_finish(oa_appmodel* m, uint64_t h, oa_appmodel_bytes effects, oa_appmodel_bytes reason, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto p = m->jobs.find(h); if (p == m->jobs.end()) throw Invalid{"job"};
        auto body = bytes(effects), failure = bytes(reason);
        if (failure.empty() && Json::parse(body).type != '{') throw Invalid{"effects"};
        const auto& job = p->second;
        // app_job substitutes the current revision on each later read. It is
        // the only growing result member: job id, outcome, reason and effects
        // are fixed by this report. Reserve the same id writer's maximum width
        // before accepting; a finished job keeps its state and answer semantics.
        auto answer = result(failure.empty() ? am::CommandOutcome::Applied : am::CommandOutcome::Failed, failure,
            job.context && !job.context->closed && job.context->epoch == job.epoch ? m->maximum_revision() : "");
        answer.job = job.id; if (failure.empty()) answer.effects = body;
        if (am::to_json(answer).size() > 262144) throw Invalid{"effects"};
        p->second.effects = body; p->second.reason = failure;
        p->second.state = failure.empty() ? am::CommandOutcome::Applied : am::CommandOutcome::Failed;
        if (p->second.context && (p->second.context->closed || p->second.context->epoch != p->second.epoch)) p->second.context.reset();
        m->finished_jobs.push_back(h);
        while (m->finished_jobs.size() > 1024) { m->jobs.erase(m->finished_jobs.front()); m->finished_jobs.pop_front(); }
        return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_job_release(oa_appmodel* m, uint64_t h, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto p = m->jobs.find(h); if (p == m->jobs.end()) return OA_APPMODEL_OK;
        p->second.held=false;
        if (!p->second.accepted) m->jobs.erase(p);
        return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_end_proposal(oa_appmodel* m, oa_appmodel_context h, oa_appmodel_bytes proposal, oa_appmodel_error* error) {
    return guarded(m, error, [&] { if (m->context(h)->proposals.erase(bytes(proposal))) m->event(OA_APPMODEL_PROPOSALS, h); return OA_APPMODEL_OK; });
}
oa_appmodel_status oa_appmodel_end_undo_group(oa_appmodel* m, oa_appmodel_context h, oa_appmodel_bytes group, oa_appmodel_error* error) {
    return guarded(m, error, [&] {
        auto c = m->context(h); auto p = c->groups.find(bytes(group));
        if (p != c->groups.end()) { m->event(OA_APPMODEL_RELEASE, h, 0, 0, p->second.callback); c->groups.erase(p); }
        return OA_APPMODEL_OK;
    });
}
oa_appmodel_status oa_appmodel_close(oa_appmodel* m, oa_appmodel_error* error) {
    // Closing answers every outstanding wait, so no deadline outlives mediation.
    return guarded(m, error, [&] { m->closed = true; for (auto& p : m->contexts) if (!p.second->closed) m->event(OA_APPMODEL_UPDATED, p.first); m->flush_waits(); return OA_APPMODEL_OK; });
}
}
