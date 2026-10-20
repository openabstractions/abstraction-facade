// The "Keep logging while the runtime restarts" example of
// abstraction-logging/cpp/README.md, compiled. The example's body below is the
// README's block line for line; given the README's path, the test fails when
// the two differ. The example is compiled and never run: it needs a runtime.
#include <abstraction/facade/client.hpp>
#include <abstraction/logging/async_handler.hpp>

#include <fstream>
#include <iostream>
#include <iterator>
#include <string>

namespace {

[[maybe_unused]] void readme_example() {
// README begin
auto machine = abstraction::facade::discover();
abstraction::logging::AsyncOptions options;
options.program = "worker";
auto events = abstraction::logging::make_async_handler(
    machine.resolve_logging_sink({}, abstraction::facade::Scope::Local), [machine] { return machine.resolve_logging_sink({}, abstraction::facade::Scope::Local); }, options);
events->log(0, "worker started", {{"component", "worker"}});
// README end
}

const char* const readme_block =
    "auto machine = abstraction::facade::discover();\n"
    "abstraction::logging::AsyncOptions options;\n"
    "options.program = \"worker\";\n"
    "auto events = abstraction::logging::make_async_handler(\n"
    "    machine.resolve_logging_sink({}, abstraction::facade::Scope::Local), [machine] { return machine.resolve_logging_sink({}, abstraction::facade::Scope::Local); }, options);\n"
    "events->log(0, \"worker started\", {{\"component\", \"worker\"}});\n";

}  // namespace

int main(int argc, char** argv) {
    if (argc < 2) return 0;
    std::ifstream in(argv[1], std::ios::binary);
    if (!in) {
        std::cerr << "cannot read " << argv[1] << '\n';
        return 1;
    }
    std::string text((std::istreambuf_iterator<char>(in)), std::istreambuf_iterator<char>());
    if (text.find(readme_block) == std::string::npos) {
        std::cerr << "the README's make_async_handler example differs from readme_async_handler.cpp\n";
        return 1;
    }
    return 0;
}
