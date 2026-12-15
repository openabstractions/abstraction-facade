#pragma once
// One version-1 log record, as an application's handler builds it, for tests
// that write through the generated sink client and check the synchronous result.
#include <abstraction/logging/rec.h>
#include <cstdint>
#include <string>
#include <utility>

namespace binding_test {
inline abstraction::logging::Record record_of(std::int64_t level, std::string msg) {
    abstraction::logging::Record record;
    record.schema = 1;
    record.time = "2026-11-24T12:00:00.000000Z";
    record.level = level;
    record.msg = std::move(msg);
    abstraction::logging::Attestation self;
    self.by = "self";
    self.uid = self.gid = self.pid = -1;
    record.identity.push_back(std::move(self));
    return record;
}
}
