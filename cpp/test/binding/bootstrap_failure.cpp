// Each shim runs in this dedicated executable; production headers use Win32.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <sddl.h>
#include <cstdlib>
#include <iostream>
static int failed_stage;
static unsigned attempts, opened, closed;
static BOOL test_open(HANDLE process, DWORD access, PHANDLE token) {
    ++attempts;
    if(failed_stage==1){SetLastError(ERROR_ACCESS_DENIED);return FALSE;}
    const auto ok=OpenProcessToken(process,access,token);
    if(ok)++opened;
    return ok;
}
static BOOL test_info(HANDLE token,TOKEN_INFORMATION_CLASS kind,LPVOID data,DWORD size,PDWORD needed) {
    if(failed_stage==2){SetLastError(ERROR_ACCESS_DENIED);return FALSE;}
    return GetTokenInformation(token,kind,data,size,needed);
}
static BOOL test_convert(PSID sid,LPSTR* text) {
    if(failed_stage==3){SetLastError(ERROR_ACCESS_DENIED);return FALSE;}
    return ConvertSidToStringSidA(sid,text);
}
static BOOL test_close(HANDLE token) {
    const auto ok=CloseHandle(token);
    if(ok)++closed;
    return ok;
}
static DWORD test_environment(LPCWSTR name,LPWSTR value,DWORD capacity) {
    if(failed_stage==4){SetLastError(ERROR_ACCESS_DENIED);return 0;}
    if(failed_stage==5)return 32769;
    return GetEnvironmentVariableW(name,value,capacity);
}
#define CloseHandle test_close
#define OpenProcessToken test_open
#define GetTokenInformation test_info
#define ConvertSidToStringSidA test_convert
#define GetEnvironmentVariableW test_environment
#include <abstraction/facade/resolution.hpp>
#undef CloseHandle
#undef OpenProcessToken
#undef GetTokenInformation
#undef ConvertSidToStringSidA
#undef GetEnvironmentVariableW
int main(){
    if(!SetEnvironmentVariableW(L"ABSTRACTION_RUNTIME_ENDPOINT",nullptr))return 6;
    for(failed_stage=1;failed_stage<=3;++failed_stage){

        try{abstraction::facade::runtime_endpoint();return 2;}
        catch(const std::system_error&e){if(e.code().value()!=ERROR_ACCESS_DENIED)return 3;}
        if(opened!=closed)return 4;
    }
    for(failed_stage=4;failed_stage<=5;++failed_stage){
        const auto before=attempts;
        try{abstraction::facade::runtime_endpoint();return 7;}
        catch(const std::system_error&e){if(e.code().value()!=(failed_stage==4?ERROR_ACCESS_DENIED:ERROR_BUFFER_OVERFLOW))return 8;}
        if(attempts!=before)return 9;
    }
    failed_stage=1;const auto previous=attempts;
    if(!SetEnvironmentVariableW(L"ABSTRACTION_RUNTIME_ENDPOINT",L"explicit-bootstrap"))return 6;
    if(abstraction::facade::runtime_endpoint()!="explicit-bootstrap"||attempts!=previous)return 5;
    std::cout<<"bootstrap failures preserve errors and handles\n";
}
