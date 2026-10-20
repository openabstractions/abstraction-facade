#include <abstraction/facade/client.hpp>
#include <abstraction/logging/async_handler.hpp>
#include <iostream>

int main() {
    try {
        auto events = abstraction::logging::make_async_handler(abstraction::facade::discover().resolve_logging_sink());
        events->log(0, "worker started", {{"component", "worker"}});
    } catch (const std::exception& error) {
        std::cerr << error.what() << '\n';
        return 1;
    }
}
