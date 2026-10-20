// start_logging with no runtime throws the facade's ResolutionError for the
// sink and installs nothing: no terminate handler, no handler thread
// (LOG-S11). Installed-runtime selection is a shim, so the case holds on any
// machine and never reaches an installed runtime.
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
#include <exception>
#include <functional>
#include <iostream>
#include <stdexcept>
#include <string>

namespace f = abstraction::facade;
static void require(bool value, const std::string& what) { if (!value) throw std::runtime_error(what); }

[[noreturn]] static void own_terminate() { std::abort(); }

static f::ResolutionError resolution_error(const std::function<void()>& call) {
    try { call(); } catch (const f::ResolutionError& e) { return e; }
    throw std::runtime_error("expected facade::ResolutionError");
}

int main() {
    try {
        std::set_terminate(own_terminate);

        auto e = resolution_error([] { f::start_logging("adopt-cpp"); });
        require(selections > 0, "the installed runtime was selected");
        require(e.status == f::kRuntimeUnavailable, "status " + e.status);
        require(e.capability == "abstraction.logging" && e.contract == "abstraction.logging/sink@1", "capability and contract");
        require(e.looked_for == "the installed runtime", "looked for " + e.looked_for);
        require(std::get_terminate() == own_terminate, "no crash hook after a failed start");
        std::cout << "PASS no runtime installed: start_logging throws runtime_unavailable for abstraction.logging/sink@1 and installs no hook\n";

#ifdef _WIN32
        const std::string absent = R"(\\.\pipe\oa-start-logging-absent)";
#else
        const std::string absent = "/nonexistent/oa-start-logging-absent.sock";
#endif
        const unsigned before = selections;
        e = resolution_error([&] { f::start_logging(f::ResolutionClient(absent), "adopt-cpp"); });
        require(e.status == f::kRuntimeUnavailable && e.contract == "abstraction.logging/sink@1", "explicit status and contract");
        require(e.looked_for == "the explicit endpoint " + absent, "explicit looked for " + e.looked_for);
        require(selections == before, "an explicit endpoint selects no installed runtime");
        require(std::get_terminate() == own_terminate, "no crash hook after a failed explicit start");
        std::cout << "PASS explicit endpoint nobody listens on: start_logging throws runtime_unavailable at that endpoint\n";
        return 0;
    } catch (const std::exception& e) {
        std::cerr << "FAIL " << e.what() << '\n';
        return 1;
    }
}
