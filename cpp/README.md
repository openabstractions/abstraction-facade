# C++ resolution bindings

*For C++ applications.*

Install status: source checkout only. Clone the sibling repositories and build
with CMake; no package registry ships these libraries.

`abstraction::facade_client` supplies service resolution through every [Machine](https://openabstractions.github.io/reference.html#concept-facade.machine-client)
capability accessor. `abstraction::facade_protocol` installs on its own with
`ABSTRACTION_FACADE_BUILD_AGGREGATE=OFF` and has no capability or transport
dependencies.

## Build and install

For a fixed, publicly obtainable revision set, use the [resolved logging example](examples/logging/README.md). Its lock file and commands require no revision selection. The instructions below describe development source builds.

Requirements: CMake 3.16 or newer, a C++17 compiler and the platform SDK.
These commands build libraries and an outside consumer. They install no OS service.

Place reviewed public source checkouts beside one another:
`abstraction-facade`, `abstraction-identity`, `abstraction-job`,
`abstraction-logging`, `abstraction-config`, `abstraction-router`, `abstraction-model`,
`abstraction-download`, `abstraction-storage`, `abstraction-asks`,
`abstraction-rights`, `abstraction-credentials`, `abstraction-inference` and
`abstraction-resource`.
Each is available at `https://github.com/openabstractions/<name>`.
Record `git rev-parse HEAD` for all fourteen and deploy that same set. CMake
uses installed dependencies or these sibling checkouts and fetches nothing.

From their common parent, set `PREFIX` to an absolute writable path and run
these commands in Bash (including Git Bash on Windows):

```sh
PREFIX="C:/work/logging-example/prefix" # edit once; on Unix use an absolute Unix path
cmake -S abstraction-facade/cpp -B build/facade -DCMAKE_BUILD_TYPE=Release -DABSTRACTION_FACADE_BUILD_AGGREGATE=ON -DCMAKE_INSTALL_PREFIX="$PREFIX"
cmake --build build/facade --config Release
cmake --install build/facade --config Release
```

The installed prefix contains the facade and its transitive client and protocol
packages: `abstraction_ipc` from `abstraction-identity/cpp`,
`abstraction_job_acceptance` from `abstraction-job/cpp`, and the client of every
capability `client.hpp` resolves, including the download request encoder for job
submissions.

On Windows these libraries use CMake's default MSVC runtime library, the DLL CRT
(`/MD`). An application built with the static CRT (`/MT`) needs libraries built
the same way: add `-DCMAKE_MSVC_RUNTIME_LIBRARY=MultiThreaded` to the first
`cmake` command (`MultiThreadedDebug` for a Debug application). Git Bash rewrites
arguments that look like paths, such as `/m`; pass MSBuild options as `-m`.

Put the application's `main.cpp` and `CMakeLists.txt` in a separate `my-app`
directory, then build using only that prefix:

```sh
cmake -S my-app -B build/my-app -DCMAKE_BUILD_TYPE=Release -DCMAKE_PREFIX_PATH="$PREFIX"
cmake --build build/my-app --config Release
```

A compatible runtime must be installed before the application runs. On Windows
default discovery starts a stopped installed runtime once; on other platforms
the service manager starts it. An absent resolver fails the accessor. The
repository's `.github/workflows/facade-binding.yml` builds the same installed
packages and records the dependency revisions of each run.

## Resolve a capability

```cpp
#include <abstraction/facade/client.hpp>
#include <abstraction/logging/async_handler.hpp>

abstraction::facade::Machine machine;
auto events = abstraction::logging::make_async_handler(machine.resolve_logging_sink());
events->log(1, "connected through resolution");
auto config = machine.resolve_config_reader()->read({});
```

`client.hpp` is generated from the service definitions. It declares one resolver
per service, named from its wire name `abstraction.<capability>/<profile>@<n>`:
`resolve_logging_sink` binds `abstraction.logging/sink@1`, `resolve_config_reader_v2`
binds `abstraction.config/reader@2`, and `resolve_router` binds
`abstraction.router/router@1`. Each is a free function
`abstraction::facade::resolve_<words>(resolver, guarantees, scope[, deadline])`
and a `Machine` member of the same name. `machine.resolve_logging_sink()` requires
no guarantees (see the
[reference vocabulary](https://openabstractions.org/reference.html#vocabulary))
and uses scope `any`. Each resolver asks the runtime for the exact capability
contract, validates the result and creates the capability client at the selected
endpoint. A returned client keeps that endpoint and never reselects or replays
work after a failure. An application that supplies a provider endpoint itself
can construct `config::Client(endpoint)` or a generated client such as
`logging::SinkClient` or `router::RouterClient` over an `ipc::FrameTransport`
directly.

An explicit absolute deadline gives resolution and the returned client one
waiting budget:

```cpp
#include <abstraction/facade/client.hpp>
#include <chrono>

abstraction::facade::Machine machine;
const auto deadline = abstraction::ipc::Clock::now() + std::chrono::seconds(2);
auto config = machine.resolve_config_reader({}, abstraction::facade::Scope::Any, deadline)->read({});
// Other typed calls use the same overload:
// machine.resolve_logging_sink({}, abstraction::facade::Scope::Any, deadline).write(record);
// machine.resolve_router({}, abstraction::facade::Scope::Any, deadline).hosts();
```

The deadline uses the monotonic IPC clock and covers the resolver, connection,
frame write and reply. An explicit binding and its copies keep the deadline,
including time the caller spends between resolution and use. Without a deadline,
resolution and each later call on the returned client get their own default
budgets. An expired deadline throws `ipc::FrameError` with `Status::Timeout`
before opening a connection. Stopping a wait cancels no provider work already
sent. `Machine.with_cancellation(token)` carries the shared IPC cancellation
token through resolution and the returned client.

### Errors

`ResolutionClient::resolve` returns the validated `ResolveResult`, including
refusal statuses. `ResolutionClient::bind_local`, which every typed accessor and
`resolve_service` use, throws `ResolutionError` when resolution yields no service.
`.status` is the resolver's refusal (`refusal()` returns it typed),
`runtime_unavailable` when no runtime could be selected, reached or activated,
`upgrade_in_progress` when activation was refused during an installer upgrade,
`invalid_resolution` for an inconsistent or weaker reference, or
`unsupported_transport` for any reference other than a concrete `local` one over
`oa-framed-local@1`. `.cause` holds the underlying `ipc::FrameError` or
`ActivationError`. `.capability`, `.contract` and `.looked_for` say what was
asked and where. The caller's cancellation, and a deadline already past, stay
`ipc::FrameError`. [RESOLUTION.md](../RESOLUTION.md#when-resolution-yields-no-service)
owns the shared table.

On Windows, a default `bind_local` whose selected installation's resolver pipe
does not exist starts that installation once. `activate_installed` (in
`activation.hpp`) runs that installation's `openabstractions.exe start` hidden,
within the call's deadline or `kDefaultActivationBudget` (20 s), and resolution
retries within 2 s. An elevated caller is refused without a launch. Exit status 1
is `upgrade_in_progress`. Exit status 3 means the caller runs inside an MSIX
packaged app with file virtualization, which `profile_view()` reports as
`virtualized(<package family>)`. Explicit endpoints, explicit server
expectations, a present server, `resolve` and `observe` never activate. On Linux
and macOS systemd and launchd own the runtime, and `activate_installed` throws
`ActivationError` of kind `Unsupported`.

## Endpoints and server trust

Default `Machine` and `ResolutionClient` select the installed runtime's identity
on their first call through the shared native selector, with the same deadline
and cancellation token as resolution. That account and program expectation
follows resolution into every selected local provider connection. Untrusted or
unavailable native proof produces a typed `ipc::FrameError`; a platform without
native selection returns `Status::ProofUnavailable`. Copies keep the first
installation snapshot. Construct a new machine to select a changed installation.

On Windows and Linux, `ABSTRACTION_RUNTIME_ENDPOINT` changes the address the
default clients connect to and keeps the installed runtime's identity
requirement. With that override and no installed runtime, resolution throws
`select installed runtime: no trusted runtime installation (untrusted)`. On
macOS the default clients use the installed LaunchAgent's fixed XPC endpoint and
ignore the variable. Go `facade.Discover()` and Python `Machine()` behave the
same way.

`Machine(endpoint)` and `ResolutionClient(endpoint, timeout_ms)` connect to an
explicit address. Attach
`with_server_expectation(ipc::ServerExpectation{kind, principal, program})` to
verify the server; without it the transport is unverified.

For development beside an installed runtime, start an isolated runtime:

```sh
openabstractions serve runtime --isolated my-app-dev --state-dir "$PWD/oa-state"
```

`go install github.com/openabstractions/abstractions/serve@<version>` installs
that command as `serve` (`serve.exe` on Windows). It derives every service
endpoint from the name, keeps jobs and its log under the state directory, and
prints the resolver endpoint as `ABSTRACTION_RUNTIME_ENDPOINT=...`. On Windows
the endpoint has the form
`\\.\pipe\openabstractions-user-<SID>-my-app-dev-runtime`. Run the command from
PowerShell or cmd, since Git Bash can rewrite `\\.\pipe\` arguments. Pass the
endpoint to an explicit client:

```cpp
#include <abstraction/facade/client.hpp>
#include <cstdlib>
#include <stdexcept>
#include <string>

// Read the value printed by the isolated runtime explicitly.
const char* configured = std::getenv("ABSTRACTION_RUNTIME_ENDPOINT");
if (!configured || !*configured) throw std::runtime_error("runtime endpoint required");
const std::string endpoint(configured);
abstraction::facade::Machine machine(endpoint);
auto jobs = abstraction::facade::resolve_job_operations(
    abstraction::facade::ResolutionClient(endpoint));
```

An absent runtime at that endpoint throws `ipc::FrameError` naming the endpoint:
`connect <endpoint>: no runtime accepted the connection (io_error)`.

## Job acceptance

`resolve_job_acceptance`, `resolve_job_operations` and `resolve_job_inventory`
return the generated job clients from `abstraction::job_acceptance`. Link
`abstraction::facade_client`. The short calls in
`<abstraction/job/recipes/job_recipes.h>` run each job step over the bound
service's channel: `submit`, `reconcile`, `follow`, `cancel` and `copy_result`.
Each stops with `abstraction::job::recipes::StepError`, which names the step and
the service's reason.

```cpp
#include <abstraction/facade/client.hpp>
#include <abstraction/job/recipes/job_recipes.h>
#include <string>
using namespace abstraction::facade;
namespace jr = abstraction::job::recipes;
namespace ipc = abstraction::ipc;
auto jobs = resolve_job_acceptance(ResolutionClient{},
                        {"abstraction.job/reconciliation@1"});
auto history = jobs->get_history_window();
auto& channel = jobs.transport();
// Persist the caller-owned key, history epoch and logical owner before sending.
std::string persisted_caller_key;      // the key this program saved before sending
std::vector<std::uint8_t> encoded_download_request;  // the request, encoded as described below
jr::SubmitInput in;
in.guarantees = {"abstraction.job/reconciliation@1"};
in.owner = history.logical_owner;
in.submission.identity.key = persisted_caller_key;
in.submission.identity.history_epoch = history.history_epoch;
in.submission.kind = "download";
in.submission.spec = encoded_download_request; // generated Request encoding, described below
auto accepted = jr::submit(channel, in);
// After an ambiguous outcome, reconcile this identity at this same endpoint.
auto recovered = jr::reconcile(channel, {in.submission.identity, accepted.owner});
```

For `encoded_download_request`, use the generated download Request encoder and
link `abstraction::download_request` from `abstraction_download_request`. The
[complete HTTP consumer](test/jobs/README.md) shows the payload and package
setup.

`submit` sends the same submission again under the same request key after a
lost reply or an `unavailable` answer, so the job is accepted once. The receipt
must name every required guarantee and come from the expected logical owner.
`reconcile` asks whether the job service accepted a request key; a definite no
seals the key against a delayed submission. `transport()` is the bound
service's channel, opened with the installed runtime's trust and the
resolver's cancellation. An expired wait never cancels the
job.

### Who owns a job

The runtime files each accepted submission under a caller scope: the
authenticated account and the absolute path of the calling executable. The
[Go client README](../go/client/README.md#who-owns-a-job) describes that scope
and how it survives restart and reinstall. The `scope` parameter of the
resolvers is a separate `abstraction::facade::Scope` value (`Local`, `Remote` or
`Any`).

Before `submit`, persist the identity, the complete submission, the binding's
reference, the required guarantees and the logical owner outside the
installation directory:

```cpp
#include <abstraction/facade/client.hpp>
using namespace abstraction::facade;

struct Saved {
    ServiceReference reference;
    std::string logical_owner;
    std::vector<std::string> required_guarantees;
    abstraction::job::acceptance::RequestIdentity identity;
};
Saved saved;  // stored outside the installation directory

auto jobs = Machine{}.resolve_job_operations({"abstraction.job/reconciliation@1"});
auto history = abstraction::job::acceptance::RecoverableAcceptanceClient<abstraction::ipc::FrameTransport>(jobs.transport()).get_history_window();
saved.reference = jobs.reference();
saved.logical_owner = history.logical_owner;
saved.required_guarantees = {"abstraction.job/reconciliation@1"};
```

After a restart or reinstall, `restore_binding` binds the saved reference again
with the installed runtime's trust, and `reconcile` asks about the saved
identity:

```cpp
#include <abstraction/facade/client.hpp>
#include <abstraction/job/recipes/job_recipes.h>
using namespace abstraction::facade;
namespace jr = abstraction::job::recipes;

struct Saved {
    ServiceReference reference;
    std::string logical_owner;
    std::vector<std::string> required_guarantees;
    abstraction::job::acceptance::RequestIdentity identity;
};
Saved saved;  // read back after the restart

auto jobs = Machine{}.restore_binding<abstraction::job::acceptance::OperationControlService>(
    saved.reference, saved.required_guarantees);
auto recovered = jr::reconcile(jobs.transport(), {saved.identity, saved.logical_owner});
```

`follow` gives each state of a job until it is complete, failed or cancelled; a
failed state carries its failure class. `cancel` records the intent, and a later
state reports whether cancellation or completion won. `copy_result` reads the
result in ranges of at most 64 KiB, several at a time, checks the operation and
total, and hands the bytes in order to an application-owned writer:

```cpp
#include <abstraction/facade/client.hpp>
#include <abstraction/job/recipes/job_recipes.h>
#include <fstream>

using namespace abstraction::facade;
namespace jr = abstraction::job::recipes;

auto jobs = resolve_job_operations(ResolutionClient{});
auto& channel = jobs.transport();
abstraction::job::acceptance::RequestIdentity identity;       // the request key this program sent
std::string owner;                       // the logical owner submit returned
std::ofstream destination("result.bin", std::ios::binary);

std::string last;
for (const auto& state : jr::follow(channel, {identity, owner})) last = wire_name(state.state);
if (last == "complete") {
    jr::CopyResultInput copy;
    copy.identity = identity;
    copy.owner = owner;
    copy.parallel = 16;
    copy.destination = [&](const std::uint8_t* data, std::size_t n) {
        destination.write(reinterpret_cast<const char*>(data), static_cast<std::streamsize>(n));
    };
    auto written = jr::copy_result(channel, copy).written;
}
```

Bytes already written stay in `destination` when a step fails. Admission-only
providers return `unsupported` for result reads.

## User configuration edits

`Machine.resolve_config_editor()` resolves `abstraction.config/editor@1` and returns
`config::Editor`.

```cpp
#include <abstraction/facade/client.hpp>

abstraction::facade::Machine machine;
auto editor = machine.resolve_config_editor();
auto snapshot = editor->read_user();
auto values = snapshot.values;
values.off["example"] = "disabled";
auto update = editor->replace_user(snapshot.revision, values);
// update.outcome is applied or conflict; update.snapshot carries current values.
```

Replacement sends only the user rung and its expected revision. A conflict
returns to the caller without retry. Cancellation ends the wait and can leave a
sent replacement's outcome unknown; read the current snapshot before another
edit.

## Runtime observations

`Machine.observe()` returns a `RuntimeObservationResult` containing the shared
`RuntimeObservation` vocabulary and an optional `std::exception_ptr error`.
Default requests cover logging, config reader, job acceptance, job operations
and config editor with local scope. All resolution calls share one five-second
deadline; the explicit overload accepts the caller's absolute deadline.

```cpp
#include <abstraction/facade/client.hpp>

abstraction::facade::Machine machine;
auto result = machine.observe();
for (const auto& capability : result.observation.capabilities) {
    if (capability.result) {
        // Inspect the original resolver status and optional selected reference.
    }
}
if (result.error) {
    // Earlier answers remain available; later requests are unobserved.
}
```

Bootstrap state defaults to unknown. Supply `BootstrapObservation` only from
independent installation or supervisor evidence. Resolution observes
eligibility; the provider authorizes the actual call.

## Per-capability packages

`ABSTRACTION_FACADE_BUILD_STORAGE`, `ABSTRACTION_FACADE_BUILD_ASKS`,
`ABSTRACTION_FACADE_BUILD_RIGHTS`, `ABSTRACTION_FACADE_BUILD_RESOURCE` and
`ABSTRACTION_FACADE_BUILD_LOGGING` each install a package
`abstraction_facade_<capability>` with target `abstraction::facade_<capability>`.
Each target links `abstraction::facade_client`, and the resolvers come from
`client.hpp`.

```cmake
find_package(abstraction_facade_storage CONFIG REQUIRED)
target_link_libraries(app PRIVATE abstraction::facade_storage)
```

```cpp
#include <abstraction/facade/client.hpp>
auto deadline = abstraction::ipc::Clock::now() + std::chrono::seconds(5);
abstraction::facade::ResolutionClient resolver;
auto content = abstraction::facade::resolve_storage(
    resolver, {}, abstraction::facade::Scope::Local, deadline);
// Open a canonical sha256 digest, then Read the returned Resource in bounded chunks.
```

A storage resource is an unverified naming lookup: hash assembled bytes
yourself. A refusal, gap or changed content never counts as the end of content.

`resolve_asks_application` and `resolve_rights_authorization` return
`asks::Client` and `rights::Client`. A relay that enforces rights for a receiver
resolves the generated `rights::api::AuthorizationService` with
`resolve_service`, calls its `decide_for` and supplies the bound subject
evidence.

`ABSTRACTION_FACADE_BUILD_RESOLUTION` installs the resolver alone as
`abstraction_facade_resolution`, target `abstraction::facade_resolution`. It
contains the generated protocol and shared IPC binding and loads no capability
package.

## Logging observation

`resolve_logging_sink`, `resolve_logging_reader` and `resolve_logging_observer`
return the bound generated `SinkClient`, `HistoryReaderClient` and
`HistoryObserverClient`; call them through `->`.
`observe(cursor, max_records, max_bytes, wait_ms)` long-polls
one selected history instance. `wait_ms` (0..30000) cannot extend the call's
default budget; pass an absolute deadline to the resolver for longer waits. At
end, later logs may still arrive. A gap requires a new traversal.

## Generated typed service binding

`abstraction::facade_resolution` binds any generated C++ service descriptor.
Install the capability's protocol package beside it. For configuration, link
`abstraction::config_client` and use:

```cpp
#include <abstraction/facade/resolution.hpp>
#include <abstraction/config/rec.h>
auto observer = abstraction::facade::resolve_service<
    abstraction::config::ConfigObserverService>(abstraction::facade::ResolutionClient{});
auto observation = observer->observe({}, "", 0);
```

Every generated service descriptor supplies its wire name, capability and typed
Client alias. The returned owning binding can move; the client reached through
`operator->` is borrowed for that binding's lifetime. The deadline overload and
the cancellation signal carry through resolution and later calls.

`BoundService::reference()` names the provider that answered, read-only, so an
application can say which provider served it (CONTRACT.md `FAC-B4`). It is the
resolver's [`ServiceReference`](https://openabstractions.github.io/reference.html#concept-facade.service-reference): `provider`, `capability`, `contract`,
`guarantees`, `scope`, `transport` and `endpoint`. It grants nothing.

```cpp
#include <cstdio>

#include <abstraction/config/rec.h>
#include <abstraction/facade/resolution.hpp>

auto observer = abstraction::facade::resolve_service<
    abstraction::config::ConfigObserverService>(abstraction::facade::ResolutionClient{});
std::printf("reused from %s\n", observer.reference().provider.c_str());
```

`bind_service<Descriptor>(reference, transport, guarantees, scope)` accepts an
explicit alternative transport and validates the same reference requirements.
That transport owns its identity, scope, waiting and framing guarantees.

## Tests

`cpp/test/binding` is an outside CMake package consumer: configure it with only
the installed prefix in `CMAKE_PREFIX_PATH`, build, then run CTest. It checks
semantic refusals and forged references, and on Windows it exercises real named
pipes with private test fixtures. Its `--runtime <endpoint>` mode resolves
logging against an external runtime, writes `cpp-resolved-log`, then reads
config; runtime integration tests supply it through `OA_CPP_RESOLUTION_PROBE`.
`--default-runtime-endpoint` prints the default endpoint for comparison with Go.
The job-only consumer is in [test/jobs](test/jobs/README.md).
