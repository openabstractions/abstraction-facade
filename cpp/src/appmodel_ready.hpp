#pragma once
// The model's readiness object behind oa_appmodel_wait_handle (ABI3, ruling
// 2026-11-24 backlog batch 49.9): a Windows manual-reset event, or the read
// end of a POSIX pipe that holds one byte while ready. Level-triggered: it
// stays signalled while next() has work, so a waiter that arrives late
// returns at once. The owner serializes set() under its state mutex.
#include <cstdint>
#include <stdexcept>
#ifdef _WIN32
// The four kernel32 functions, declared here so <windows.h> and its macros
// stay out of the core's translation unit. HANDLE is void*, BOOL is int.
extern "C" {
__declspec(dllimport) void* __stdcall CreateEventW(void*, int, int, const wchar_t*);
__declspec(dllimport) int __stdcall SetEvent(void*);
__declspec(dllimport) int __stdcall ResetEvent(void*);
__declspec(dllimport) int __stdcall CloseHandle(void*);
}
#else
#include <cerrno>
#include <fcntl.h>
#include <unistd.h>
#endif

namespace abstraction::facade::appmodel::core {

class Ready {
public:
    Ready() {
#ifdef _WIN32
        event_ = CreateEventW(nullptr, 1, 0, nullptr);
        if (!event_) throw std::runtime_error("ready event");
#else
        if (pipe(fds_) != 0) throw std::runtime_error("ready pipe");
        for (int fd : fds_) {
            if (fcntl(fd, F_SETFD, FD_CLOEXEC) != 0 || fcntl(fd, F_SETFL, fcntl(fd, F_GETFL) | O_NONBLOCK) != 0) {
                close(fds_[0]); close(fds_[1]); throw std::runtime_error("ready pipe flags");
            }
        }
#endif
    }
    ~Ready() {
#ifdef _WIN32
        CloseHandle(event_);
#else
        close(fds_[0]); close(fds_[1]);
#endif
    }
    Ready(const Ready&) = delete;
    Ready& operator=(const Ready&) = delete;

    // The value oa_appmodel_wait_handle reports: the HANDLE, or the fd.
    uint64_t native() const {
#ifdef _WIN32
        return static_cast<uint64_t>(reinterpret_cast<uintptr_t>(event_));
#else
        return static_cast<uint64_t>(fds_[0]);
#endif
    }

    // Signal or clear. False when the OS refused the change.
    bool set(bool ready) noexcept {
        if (ready == signalled_) return true;
#ifdef _WIN32
        if (!(ready ? SetEvent(event_) : ResetEvent(event_))) return false;
#else
        char byte = 1;
        ssize_t n;
        do n = ready ? write(fds_[1], &byte, 1) : read(fds_[0], &byte, 1);
        while (n < 0 && errno == EINTR);
        if (n != 1) return false;
#endif
        signalled_ = ready;
        return true;
    }

private:
    bool signalled_ = false;
#ifdef _WIN32
    void* event_ = nullptr;
#else
    int fds_[2] = {-1, -1};
#endif
};

} // namespace abstraction::facade::appmodel::core
