// start_logging returns at once with no runtime: the crash hook installs,
// check throws the facade's ResolutionError for the sink, and close reports
// the record that was not delivered (LOG-S11). Installed-runtime selection is
// a shim, so the case holds on any machine and never reaches an installed
// runtime. On Windows a stand-in runtime that answers five seconds late still
// receives the first record, delivered by close without a deadline.
#include <abstraction/ipc/client.h>
#include <cstdint>
static unsigned selections;
static oa_ipc_status shim_select(uint32_t, oa_ipc_cancellation*, oa_ipc_runtime_selection** out) {
    ++selections;
    *out = nullptr;
    return OA_IPC_UNTRUSTED;
}
#define oa_ipc_select_runtime shim_select
#include <abstraction/facade/logging_start.hpp>
#undef oa_ipc_select_runtime
#include <abstraction/facade/client.hpp>
#include <atomic>
#include <chrono>
#include <exception>
#include <functional>
#include <iostream>
#include <mutex>
#include <stdexcept>
#include <string>
#include <thread>
#include <vector>
#ifdef _WIN32
#define NOMINMAX
#include <windows.h>
#endif

namespace f = abstraction::facade;
using namespace std::chrono_literals;
static void require(bool value, const std::string& what) { if (!value) throw std::runtime_error(what); }

[[noreturn]] static void own_terminate() { std::abort(); }

static f::ResolutionError resolution_error(const std::function<void()>& call) {
    try { call(); } catch (const f::ResolutionError& e) { return e; }
    throw std::runtime_error("expected facade::ResolutionError");
}

#ifdef _WIN32
// A named pipe that serves up to `exchanges` connections, one frame each, as
// a receiver that answers a channel opening (IPC-S1, IPC-S6, IPC-S7). An
// empty reply answers nothing, as a one-way write expects.
class Pipe {
    HANDLE pipe_;
    std::thread worker_;
    static void io(HANDLE p, void* bytes, DWORD count, bool write) {
        auto* b = static_cast<char*>(bytes);
        while (count) {
            DWORD n = 0;
            BOOL ok = write ? WriteFile(p, b, count, &n, nullptr) : ReadFile(p, b, count, &n, nullptr);
            if (!ok || !n) throw std::runtime_error("fixture pipe I/O failed");
            b += n;
            count -= n;
        }
    }
    static unsigned word(HANDLE p) {
        unsigned char h[4];
        io(p, h, 4, false);
        return (unsigned(h[0]) << 24) | (unsigned(h[1]) << 16) | (unsigned(h[2]) << 8) | h[3];
    }
    static void put(HANDLE p, unsigned v) {
        unsigned char h[4] = {static_cast<unsigned char>(v >> 24), static_cast<unsigned char>(v >> 16),
                              static_cast<unsigned char>(v >> 8), static_cast<unsigned char>(v)};
        io(p, h, 4, true);
    }
    static unsigned plain_header(HANDLE p) {
        unsigned h = word(p);
        if (h == 0xBFFFFFFEu) { put(p, 0x60000000u); h = word(p); }
        else if (h == 0xBFFFFFFFu) { put(p, 1u << 29); h = word(p); }
        else if (h & 0x80000000u) { put(p, 0); h &= 0x3FFFFFFFu; }
        return h;
    }

public:
    std::string endpoint;
    Pipe(const std::string& name, std::function<std::string(const std::string&)> serve, unsigned exchanges) {
        endpoint = R"(\\.\pipe\oa-start-logging-)" + name + "-" + std::to_string(GetCurrentProcessId());
        pipe_ = CreateNamedPipeA(endpoint.c_str(), PIPE_ACCESS_DUPLEX, PIPE_TYPE_BYTE | PIPE_WAIT, 1, 1 << 20, 1 << 20, 0, nullptr);
        require(pipe_ != INVALID_HANDLE_VALUE, "fixture pipe");
        worker_ = std::thread([this, serve, exchanges] {
            try {
                for (unsigned exchange = 0; exchange < exchanges; ++exchange) {
                    if (!ConnectNamedPipe(pipe_, nullptr) && GetLastError() != ERROR_PIPE_CONNECTED) return;
                    std::string frame(plain_header(pipe_), '\0');
                    io(pipe_, frame.data(), static_cast<DWORD>(frame.size()), false);
                    auto reply = serve(frame);
                    if (!reply.empty()) {
                        put(pipe_, static_cast<unsigned>(reply.size()));
                        io(pipe_, reply.data(), static_cast<DWORD>(reply.size()), true);
                        FlushFileBuffers(pipe_);
                    }
                    DisconnectNamedPipe(pipe_);
                }
            } catch (...) {
                DisconnectNamedPipe(pipe_);
            }
        });
    }
    ~Pipe() {
        CancelSynchronousIo(worker_.native_handle());
        worker_.join();
        CloseHandle(pipe_);
    }
};

// Resolves every logging contract to its fixture endpoint.
struct LoggingResolver : f::Resolver {
    std::string sink, crash;
    f::ResolveResult resolve_on_machine(const f::ResolveRequest&, const std::string&) override {
        throw std::logic_error("named-machine resolution is outside this fixture");
    }
    f::ResolveResult resolve(const f::ResolveRequest& q) override {
        f::ResolveResult r;
        r.status = f::ResolutionStatus::Resolved;
        f::ServiceReference ref;
        ref.provider = "stand-in";
        ref.capability = q.capability;
        ref.contract = q.contracts.at(0);
        ref.guarantees = q.guarantees;
        ref.scope = f::Scope::Local;
        ref.transport = "oa-framed-local@1";
        ref.endpoint = ref.contract == "abstraction.logging/sink@1" ? sink : crash;
        r.reference = ref;
        return r;
    }
};

// A runtime proving a program it has not seen before: its first resolution
// answers five seconds late.
static void late_runtime() {
    std::mutex mutex;
    std::vector<std::string> writes;
    Pipe sink("sink", [&](const std::string& frame) {
        std::lock_guard<std::mutex> lock(mutex);
        writes.push_back(frame);
        return std::string{};
    }, 4);
    LoggingResolver catalogue;
    catalogue.sink = sink.endpoint;
    catalogue.crash = R"(\\.\pipe\oa-start-logging-no-crash-service)";
    f::ResolverDispatcher dispatcher(catalogue);
    std::atomic<unsigned> answered{0};
    Pipe resolver("resolver", [&](const std::string& frame) {
        if (answered++ == 0) std::this_thread::sleep_for(5s);
        return dispatcher.exchange_frame(frame);
    }, 4);
    const auto began = std::chrono::steady_clock::now();
    auto log = f::start_logging(f::ResolutionClient(resolver.endpoint), "first-run");
    require(log.info("first record"), "the record queued");
    require(std::chrono::steady_clock::now() - began < 1s, "start_logging returned at once");
    auto counts = log.close();
    require(std::chrono::steady_clock::now() - began >= 5s, "close waited for the runtime");
    require(counts.written == 1 && counts.failed == 0, "written " + std::to_string(counts.written) + ", failed " + std::to_string(counts.failed));
    std::lock_guard<std::mutex> lock(mutex);
    require(writes.size() == 1 && writes[0].find("first record") != std::string::npos, "the sink received the record once");
    require(counts.last_error.empty() && !counts.failing, "no delivery failed: " + counts.last_error);
    std::cout << "PASS a runtime that answers five seconds late receives the first record\n";
}
#endif

int main() {
    try {
        std::set_terminate(own_terminate);

        auto began = std::chrono::steady_clock::now();
        auto log = f::start_logging("adopt-cpp");
        require(std::chrono::steady_clock::now() - began < 1s, "start_logging returned at once");
        require(std::get_terminate() != own_terminate, "the crash hook installed at start");
        require(log.info("first record"), "the record queued");
        auto e = resolution_error([&] { log.check(); });
        require(selections > 0, "the installed runtime was selected");
        require(e.status == f::kRuntimeUnavailable, "status " + e.status);
        require(e.capability == "abstraction.logging" && e.contract == "abstraction.logging/sink@1", "capability and contract");
        require(e.looked_for == "the installed runtime", "looked for " + e.looked_for);
        auto counts = log.close();
        require(counts.failed == 1 && counts.written == 0 && counts.queued == 0, "close counts the record failed");
        require(counts.last_error.find("runtime_unavailable") != std::string::npos, "close names the cause: " + counts.last_error);
        std::cout << "PASS no runtime installed: start_logging returns, check throws runtime_unavailable, close reports 1 record\n";
        std::set_terminate(own_terminate);

#ifdef _WIN32
        const std::string absent = R"(\\.\pipe\oa-start-logging-absent)";
#else
        const std::string absent = "/nonexistent/oa-start-logging-absent.sock";
#endif
        const unsigned before = selections;
        auto explicit_log = f::start_logging(f::ResolutionClient(absent), "adopt-cpp");
        e = resolution_error([&] { explicit_log.check(); });
        require(e.status == f::kRuntimeUnavailable && e.contract == "abstraction.logging/sink@1", "explicit status and contract");
        require(e.looked_for == "the explicit endpoint " + absent, "explicit looked for " + e.looked_for);
        require(selections == before, "an explicit endpoint selects no installed runtime");
        std::cout << "PASS explicit endpoint nobody listens on: check throws runtime_unavailable at that endpoint\n";
        std::set_terminate(own_terminate);
#ifdef _WIN32
        late_runtime();
#endif
        return 0;
    } catch (const std::exception& e) {
        std::cerr << "FAIL " << e.what() << '\n';
        return 1;
    }
}
