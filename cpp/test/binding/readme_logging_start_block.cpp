#include <abstraction/facade/logging_start.hpp>

int main() {
    auto log = abstraction::facade::start_logging("my-app");
    log.info("worker started", {{"component", "indexer"}});
}
