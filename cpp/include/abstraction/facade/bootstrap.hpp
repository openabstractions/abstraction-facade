#pragma once
#include <abstraction/ipc/bootstrap.hpp>
#include <cstdlib>
#include <filesystem>
#include <stdexcept>
#include <string>
#ifndef _WIN32
#include <cerrno>
#include <sys/stat.h>
#include <unistd.h>
#endif

namespace abstraction::facade::bootstrap {
inline void validate_service(const std::string& service) {
 if(service.empty())throw std::runtime_error("bootstrap: empty service");
 for(char c:service)if(!((c>='a'&&c<='z')||(c>='0'&&c<='9')||c=='-'))throw std::runtime_error("bootstrap: invalid service");
}
// Facade owns service names; native IPC owns the account-address primitive.
inline std::string endpoint(const std::string& service){
 validate_service(service);return ipc::account_endpoint(service);
}
inline std::string installed_endpoint(const std::string& service){
 validate_service(service);
#ifdef __APPLE__
 return "xpc:com.openabstractions."+service;
#else
 return endpoint(service);
#endif
}
inline std::string runtime_endpoint(){
 return ipc::runtime_endpoint();
}
}
