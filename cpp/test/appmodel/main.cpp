#include "fixture.hpp"
#include "corpus.hpp"
#include <cstdlib>
#include <new>

namespace {
thread_local bool count_allocations = false;
thread_local size_t allocated_bytes = 0;
}
void* operator new(std::size_t size) {
    if (count_allocations) allocated_bytes += size;
    if (auto* p = std::malloc(size ? size : 1)) return p;
    throw std::bad_alloc();
}
void* operator new[](std::size_t size) { return ::operator new(size); }
void operator delete(void* p) noexcept { std::free(p); }
void operator delete[](void* p) noexcept { std::free(p); }
void operator delete(void* p, std::size_t) noexcept { std::free(p); }
void operator delete[](void* p, std::size_t) noexcept { std::free(p); }

namespace {
using namespace appmodel_corpus;
std::string change_reply(Declared& app, const std::string& after, size_t* allocated = nullptr) {
    const std::string method = "app_changes";
    const auto raw = rec::to_json(rec::ChangesRequest{app.ref(), after, 0});
    const auto id = oa_appmodel_request_id(app.core);
    allocated_bytes = 0; count_allocations = allocated != nullptr;
    const auto status = oa_appmodel_submit(app.core, id, span(method), span(raw), nullptr);
    count_allocations = false;
    if (allocated) *allocated = allocated_bytes;
    ok(status);
    for (;;) {
        oa_appmodel_event event{}; oa_appmodel_buffer out{app.buffer.data(), app.buffer.size(), 0};
        ok(oa_appmodel_next(app.core, &event, &out, nullptr));
        if (event.kind == OA_APPMODEL_REPLY && event.request == id) return {out.data, out.size};
    }
}
rec::ChangeBatch page_oracle(const rec::ContextRef& context, const std::string& latest,
                           const std::vector<rec::Change>& changes, size_t bound) {
    rec::ChangeBatch out; out.context = context; out.outcome = rec::ReadingOutcome::Page; out.revision = latest;
    for (const auto& change : changes) {
        auto previous = out.revision;
        out.changes.push_back(change); out.revision = change.revision;
        if (out.changes.size() > 1 && rec::to_json(out).size() > bound) {
            out.changes.pop_back(); out.revision = previous; break;
        }
    }
    return out;
}
void change_sizing_cases(const std::filesystem::path& directory) {
    for (size_t bound : {size_t(4096), size_t(65536), size_t(262144)}) {
        auto declaration = base_application(directory); set_bound(declaration, "snapshot_bytes", bound);
        declaration.object["instance"] = parse(quote("i\"\\\n<&\xc3\xa9"));
        Declared app(declaration); auto start = revision(app), after = start;
        std::vector<rec::Change> steps;
        for (const auto& value : {std::string(1200, 'a') + "\"\\\n\t<&\xc3\xa9", std::string(2400, 'b'), std::string(33000, 'c'), std::string(40, 'd')}) {
            app.entity("n1").object["properties"].object["text"] = parse(quote(value)); commit(app);
            auto one = rec::from_json<rec::ChangeBatch>(change_reply(app, after));
            require(one.changes.size() == 1, "single change omitted at page bound");
            steps.push_back(one.changes.front()); after = one.revision;
        }
        const auto expected = rec::to_json(page_oracle(app.ref(), after, steps, bound));
        require(change_reply(app, start) == expected, "incremental change page differs from canonical whole-page oracle");
        auto quiet = rec::from_json<rec::ChangeBatch>(change_reply(app, after));
        require(quiet.changes.empty() && quiet.revision == after, "quiet page changed");
    }
    // Determine the payload padding from the canonical two-change encoding,
    // then receive exact-bound and one-byte-over pages through the real core.
    size_t padding = 0;
    for (int pass = 0; pass < 3; ++pass) {
        auto declaration = base_application(directory); set_bound(declaration, "snapshot_bytes", 4096);
        Declared app(declaration); auto start = revision(app), after = start;
        std::vector<rec::Change> steps;
        for (int n = 0; n < 2; ++n) {
            app.entity("n1").object["properties"].object["text"] = parse(quote(std::string(1000 + (n ? padding : 0), n ? 'b' : 'a'))); commit(app);
            auto one = rec::from_json<rec::ChangeBatch>(change_reply(app, after)); steps.push_back(one.changes.at(0)); after = one.revision;
        }
        const auto full = rec::to_json(page_oracle(app.ref(), after, steps, 262144));
        if (pass == 0) { require(full.size() < 4096, "boundary fixture too large"); padding = 4096 - full.size(); continue; }
        const auto actual = change_reply(app, start);
        require(actual == rec::to_json(page_oracle(app.ref(), after, steps, 4096)), "change boundary wire bytes differ");
        require(full.size() == size_t(4095 + pass), "change boundary fixture size");
        require(rec::from_json<rec::ChangeBatch>(actual).changes.size() == size_t(pass == 1 ? 2 : 1), "change page exact/overflow boundary");
        ++padding;
    }
    size_t work[2]{};
    for (size_t run = 0; run < 2; ++run) {
        const size_t count = 128 << run;
        auto declaration = base_application(directory); set_bound(declaration, "snapshot_bytes", 262144); set_bound(declaration, "retained_revisions", 256);
        Declared app(declaration); const auto start = revision(app);
        for (size_t n = 0; n < count; ++n) {
            app.entity("n1").object["properties"].object["text"] = parse(quote(std::to_string(n) + std::string(64, 'x'))); commit(app);
        }
        auto raw = change_reply(app, start, &work[run]);
        require(rec::from_json<rec::ChangeBatch>(raw).changes.size() == count, "allocation fixture was paginated");
    }
    std::cout << "change sizing allocation bytes 128=" << work[0] << " 256=" << work[1] << '\n';
    // Requested allocation bytes measure serialization work without a clock.
    // Whole-batch serialization per append grows about fourfold here.
    require(work[1] < 3 * work[0], "changes page sizing repeats whole-batch serialization");
}
// ABI3: the wait handle is signalled while next() has work, cleared once it is
// drained, signalled by a commit that answers a wait, and signalled by the
// core itself when a wait's deadline passes with no change.
void wait_handle_cases(const std::filesystem::path& directory) {
    Declared app(base_application(directory)); NativeFlow flow{app};
    uint64_t handle = 0; ok(oa_appmodel_wait_handle(app.core, &handle));
    require(oa_appmodel_wait_handle(app.core, nullptr) == OA_APPMODEL_INVALID, "null wait handle out admitted");
    require(oa_appmodel_wait_handle(nullptr, &handle) == OA_APPMODEL_INVALID, "null model admitted");
    flow.pump();
    require(!ready_within(app.core, 0), "drained core still signalled");
    auto described = flow.send("app_describe", "{}");
    require(ready_within(app.core, 0), "queued reply not signalled");
    flow.pump(); require(flow.replies.count(described) == 1, "describe reply missing");
    require(!ready_within(app.core, 0), "drained reply still signalled");
    const auto r = revision(app); flow.pump();
    auto raw = [&](int wait) { return "{\"context\":" + reference(app) + ",\"after_revision\":" + quote(r) + ",\"wait_ms\":" + std::to_string(wait) + '}'; };
    auto started = std::chrono::steady_clock::now();
    auto quiet = flow.send("app_changes", raw(60)); flow.pump();
    require(!flow.replies.count(quiet) && !ready_within(app.core, 0), "a waiting change signalled before its deadline");
    require(ready_within(app.core, 5000), "deadline did not signal the wait handle");
    require(std::chrono::steady_clock::now() - started >= std::chrono::milliseconds(50), "wait handle signalled early");
    flow.pump(); require(flow.replies.count(quiet) == 1, "deadline reply missing"); flow.replies.clear();
    require(!ready_within(app.core, 0), "answered wait still signalled");
    auto waiting = flow.send("app_changes", raw(20000)); flow.pump();
    require(!ready_within(app.core, 0), "long wait signalled");
    app.person(parse(R"({"person":"set","entity":"n1","property":"text","value":"wake"})"));
    require(ready_within(app.core, 0), "a change that answers a wait did not signal");
    flow.pump(); require(flow.replies.count(waiting) == 1, "woken wait reply missing");
    std::cout << "wait handle PASS\n";
}
// An empty tool record is accepted by the Envelope member grammar alone; the
// one-member rule of from_json<Envelope> (members = "one") never applies to it.
void empty_record_cases() {
    Fixture f;
    for (const std::string empty : {"{}", " { } "}) {
        require(rec::from_json<rec::ContextPage>(f.request("app_contexts", empty)).outcome == rec::ReadingOutcome::Page, "empty app_contexts record refused");
        require(rec::from_json<rec::DescriptionResult>(f.request("app_describe", empty)).outcome == rec::ReadingOutcome::Page, "empty app_describe record refused");
    }
    require(rec::from_json<rec::ContextPage>(f.request("app_contexts", "{\"x\":1}")).outcome != rec::ReadingOutcome::Page, "app_contexts admitted an unknown member");
}
}

int main(int argc, char** argv) {
    try {
    empty_record_cases();
    { Fixture fixture; command_name_boundary_cases(fixture); }
    if (argc == 2 && std::string(argv[1]) == "name-boundary") return 0;
    schema_cases();
    bytes_and_lifetime_cases();
    selection_projection_cases();
    registration_priority_cases();
    pointer_host_cases();
    commit_patch_cases();
    callback_fault_replay_cases();
    Fixture fixture;
    callback_slice(fixture);
    if (argc == 2) wait_handle_cases(argv[1]);
    if (argc == 2) change_sizing_cases(argv[1]);
    if (argc == 2) appmodel_corpus::run_all(argv[1], [](const auto& session, const auto& name) {
        appmodel_corpus::Declared app(appmodel_corpus::field(session, "application"));
        appmodel_corpus::replay(app, session, name);
    });
    } catch (const std::exception& error) {
        std::cerr << "AppModel core test: " << error.what() << std::endl;
        return 1;
    }
}
