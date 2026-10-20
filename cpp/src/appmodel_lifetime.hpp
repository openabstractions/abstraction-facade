#pragma once
#include <abstraction/facade/appmodel.h>
#include <string_view>
namespace abstraction::facade::appmodel::core {
void retain_session(oa_appmodel*);
void release_session(oa_appmodel*);
oa_appmodel_status submit_activation(oa_appmodel*, uint64_t request, uint64_t callback, std::string_view payload, oa_appmodel_error*);
oa_appmodel_status retain_callback(oa_appmodel*, uint64_t callback);
oa_appmodel_status retire_callback(oa_appmodel*, uint64_t callback);
bool has_command(oa_appmodel*, std::string_view name);
}
