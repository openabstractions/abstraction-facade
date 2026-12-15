# abstraction-facade

*For applications. Operators add providers as [Start here](#start-here)
describes.*

The facade is the OA client library, the entry point an application adds to
reach OA services. It finds an allowed service for each capability and returns
a typed client. The application's code stays the same whichever provider or
machine does the work. The service keeps its data, credentials and execution
state.

An application can keep work running, call a model, read shared content, write
an event, ask a person or find an open application. It states the service and
guarantees it requires, and selection and failures stay explicit. The same code
works with a built-in service or an operator's existing downloader, model engine
or remote provider.

The [permission journey](https://github.com/openabstractions/abstractions/blob/main/examples/rights-playground/README.md)
follows a resolved service from missing access through native consent, a saved
rule and a real credential-bearing operation.

## Start here

Use the aggregate facade when an application needs one or more OA services.
Choose a narrow language package when dependency size matters:

| Language | Starting point | Native installed-runtime connector |
| --- | --- | --- |
| Go | `facade.Discover()` | Included |
| C++17 | [`abstraction::facade::Machine`](https://openabstractions.github.io/reference.html#concept-facade.machine-client) | `abstraction::facade_client` |
| Python | `Machine()` | Shared native library |
| Rust | `abstraction_facade_native::Machine` plus a capability trait | `rust-native` |
| JavaScript | `new Machine(null, {connector})` plus a generated client | `@openabstractions/ipc` |

Give every resolution and call a finite budget. Ask for the exact service,
placement and guarantees the operation needs. Keep a durable job's binding and
request identity before submitting it. A resolution error carries the stage and
typed status needed to present an unavailable, forbidden or incompatible
service accurately.

Operators add an existing provider with `openabstractions provider add`,
inspect providers with `provider list`, and remove one from future selection
with `provider remove`. Work already accepted continues with the same provider.
`openabstractions applications` finds or opens visible programs; see
[Application directory and activation](#application-directory-and-activation).

## Resolution

The `abstraction.facade/resolver@1` interface is declared in
[facade.thrift](facade.thrift), and [RESOLUTION.md](RESOLUTION.md) owns its
selection and refusal semantics. An application names a capability, one or more
exact acceptable service identities, required guarantees and a placement
(`local`, `remote` or `any`). The resolver selects the first ready, authorized,
compatible candidate in policy order, or fails at the first unsatisfied stage
(`unavailable`, `forbidden`, `incompatible`, `unmet_requirements`, `not_ready`).
A resolved reference is a candidate binding. The service boundary rechecks
authority on every call.

Each language's default machine resolves through the installed runtime. Each
accessor checks the returned capability, exact service, requested guarantees,
placement, endpoint and transport before creating the typed client. Storage
resolution names a resource without verifying it; hash assembled bytes yourself.

## Go

Requirements: Go 1.26 or newer and a running compatible runtime.

```go
package main

import (
    "context"
    "log"
    "time"

    facade "github.com/openabstractions/abstraction-facade/go"
    logging "github.com/openabstractions/abstraction-logging/go/abstraction/logging"
)

func main() {
    ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
    defer cancel()
    events, err := facade.Discover().ResolveLoggingSink(ctx, facade.Requirements{})
    if err != nil {
        log.Fatal(err)
    }
    record := logging.Record{Schema: 1, Time: logging.FormatTimestamp(time.Now()), Msg: "worker started",
        Attrs: map[string]string{"component": "worker"}}
    if err := events.WithContext(ctx).Write(record); err != nil {
        log.Fatal(err)
    }
}
```

`facade.Discover()` returns `*Machine`, an alias for `client.Machine` in
`github.com/openabstractions/abstraction-facade/go/client`. Each `Resolve*`
method binds one service, named from its wire name: `ResolveLoggingSink` binds
`abstraction.logging/sink@1`. `Observe` scans several requests at once for
diagnostics. The [package
reference](https://pkg.go.dev/github.com/openabstractions/abstraction-facade/go/client)
lists every method. `RestoreBinding` binds a saved `Binding.Reference()` again
after a restart without resolving again. `NewVerified` and `WithProviderTrust` bind an explicit
endpoint with independent server trust. `New` and `NewUnverified` bind an
endpoint without server trust.

`ResolveInferenceChat` binds `abstraction.inference/chat@1` the same way:

```go
package main

import (
    "context"
    "errors"
    "log"
    "time"

    facade "github.com/openabstractions/abstraction-facade/go"
)

func main() {
    ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
    defer cancel()

    _, err := facade.Discover().ResolveInferenceChat(ctx, facade.Requirements{})
    if err != nil {
        var resolveErr *facade.ResolutionError
        if errors.As(err, &resolveErr) {
            switch resolveErr.Status {
            case "forbidden":
                log.Fatal("this program's account cannot resolve any inference server")
            case "not_ready":
                log.Fatal("the resolved server is not ready yet")
            case "unavailable":
                log.Fatal("no inference server is configured on this machine")
            }
        }
        log.Fatal(err)
    }
}
```

`resolveErr.Status` carries the resolver's refusal words from
[When resolution yields no service](#when-resolution-yields-no-service).
`forbidden` comes from the resolution boundary's own peer check. A missing
per-server `complete` grant is decided inside the call and arrives as
`reply.Outcome` `not_permitted` (abstraction-inference's [contract
page](https://github.com/openabstractions/abstraction-inference/blob/main/CONTRACT.md)
INF-A2). The inference [chat example](https://github.com/openabstractions/abstraction-inference/blob/main/README.md#chat-with-a-model)
is the full program.

Build the application before granting it rights. `rights grant` binds to the
built binary's absolute path, and `go run` starts a fresh temporary binary on
every run.

Create an application module and add the facade and inference modules:

```sh
go mod init example.com/my-app
go get github.com/openabstractions/abstraction-facade/go@latest github.com/openabstractions/abstraction-inference/go@latest
go build -o app.exe .
```

The example uses the typed accessor names that publish with 0.9.0. In the
published v0.8.0 modules the `chat@1` accessor is `ResolveInference`.

Job recovery, request identity and the scope a submission is filed under are
in [go/client/README.md](go/client/README.md).

## C++17

```cmake
cmake_minimum_required(VERSION 3.16)
project(my_app LANGUAGES CXX)
find_package(abstraction_facade CONFIG REQUIRED)
add_executable(my_app main.cpp)
target_link_libraries(my_app PRIVATE abstraction::facade_client)
```

```cpp
#include <abstraction/facade/client.hpp>
#include <abstraction/logging/async_handler.hpp>
#include <iostream>

int main() {
    try {
        abstraction::facade::Machine machine;
        auto events = abstraction::logging::make_async_handler(machine.resolve_logging_sink());
        events->log(0, "worker started", {{"component", "worker"}});
    } catch (const std::exception& error) {
        std::cerr << error.what() << '\n';
        return 1;
    }
}
```

The generated `client.hpp` declares one resolver per service, named from its
wire name, as a free function `abstraction::facade::resolve_<words>` and a
`Machine` member of the same name. `abstraction::facade_client` links every
capability client those resolvers return. Build, install, narrow packages and
job recovery: [cpp/README.md](cpp/README.md).

## Python

```python
import logging
from abstraction.facade.client import Machine
from abstraction.logging.handler import ServiceHandler

handler = ServiceHandler(Machine().resolve_logging_sink(), program="my-app")
logging.getLogger().addHandler(handler)
logging.getLogger("my-app").warning("disk %s nearly full", "D:")
```

`Machine` selects the installed runtime's identity on first use. Its
`resolve_<words>` accessors follow the same wire-name rule as C++.
Install: [py/README.md](py/README.md).

## Rust

`Machine<C>` in the `abstraction-facade-service` crate (`rust/`) needs a
`Connector` and offers the generic `resolve_service`. Each capability is a
separate crate adding an extension trait whose `resolve_<words>` methods follow
the wire-name rule:

| crate | trait |
| --- | --- |
| `rust-config` | `ConfigMachine` |
| `rust-logging` | `LoggingMachine` |
| `rust-jobs` | `JobMachine` |
| `rust-storage` | `StorageMachine` |
| `rust-asks` | `AsksMachine` |
| `rust-rights` | `RightsMachine` |
| `rust-credentials` | `CredentialsMachine` |
| `rust-resource` | `ResourceMachine` |
| `rust-router` | `RouterMachine` |
| `rust-model` | `ModelMachine` |
| `rust-inference` | `InferenceMachine` |

`rust-log-over-abstraction-logging` is the `log-over-abstraction-logging`
crate. Its `start` starts `rust-logging`'s adoption and carries the `log`
crate's macros into it. It is the one OpenAbstractions crate that depends on a
crate from crates.io.

`rust-native` supplies `NativeConnector`, the installed shared IPC connector.
Its `discover()` selects the installed runtime's identity through the shared C
ABI selector and requires it on the resolver and provider connections. Package
detail: [rust/README.md](rust/README.md).

## JavaScript

```js
import {Machine} from '@openabstractions/facade';
import {NativeConnector} from '@openabstractions/ipc';
import {SinkClient} from '@openabstractions/logging';
const connector = new NativeConnector();
const machine = new Machine(null, {connector});
const binding = await machine.resolveService('abstraction.logging/sink@1');
const log = binding.client(SinkClient);
```

The JavaScript package has one generic `resolveService(contract)` method. A
connector supplies `supports(scope, transport)` and `connect`.
`new Machine(null, {connector})` selects the installed runtime through
`connector.runtimeEndpoint()` at each resolution. The connector needs explicit
server-trust configuration. Detail: [javascript/README.md](javascript/README.md).

## When resolution yields no service

Every accessor reports a failed resolution as one error type carrying a status,
the requested capability and contract, what was looked for, and a cause.
[RESOLUTION.md](RESOLUTION.md#when-resolution-yields-no-service) holds the full
table and each language's error shape.

| status | meaning |
| --- | --- |
| `runtime_unavailable` | No runtime could be selected, or the selected or explicit endpoint could not be reached. |
| `invalid_resolution` | The resolver answered, and the answer failed validation. |
| `unsupported_transport` | The resolver selected a reference whose placement or transport this binding cannot use. |
| `invalid_request` | The request was refused before it was sent. |
| the resolver's own refusal | `unavailable`, `forbidden`, `incompatible`, `unmet_requirements` or `not_ready`, from [Resolution](#resolution). |

The caller's own cancellation, and a waiting budget already spent when
resolution starts, stay the transport error. Python and JavaScript report a
pre-spent budget as `runtime_unavailable`.

On Android, resolving through the installed runtime reports `runtime_unavailable`
with the platform named in the error and its message, before any selection.
[RESOLUTION.md, "Unsupported platforms"](RESOLUTION.md#unsupported-platforms)
lists how each language detects it and shows how to read a refusal.

On macOS the facade selects the installed runtime through the LaunchAgent's
fixed XPC endpoint. The release ships a signed macOS package.

## Runtime

The runtime is one program, `openabstractions serve runtime`. Installed, a
platform supervisor starts it as the background service. Run directly, the same
command starts it in the foreground for development. It composes logging,
configuration and job hosts by default. Routing requires a separately registered
routing provider. `--jobs-root` and `--jobs-owner` enable recoverable job
admission over the existing job provider. `openabstractions start` and `status`
drive an installed runtime. A client of a foreground host needs an explicit
endpoint and an independent server expectation.

On Windows the default bootstrap endpoint is
`\\.\pipe\openabstractions-user-<process-token SID>-runtime-v1`. An endpoint
environment variable supplies an address and never installation trust. An
absent resolver or unavailable capability is an error, and no accessor falls
back to a local provider. The Go `runtime` package
(`github.com/openabstractions/abstraction-facade/go/runtime`) is a user-runtime
composition permitting only its own service-account principal.

Accepted job work stays with its original owner. Persist the request identity
and binding, and reconcile an uncertain outcome against them. Cancelling a wait
ends only the caller's wait; `CancelWork`/`cancel_work` requests cancellation of
accepted work. Server trust on every connector and a waiting budget shared
across subsequent capability calls are not built; see
[RESOLUTION.md](RESOLUTION.md).

## Where it sits

Resolves [abstraction-logging](https://github.com/openabstractions/abstraction-logging),
[abstraction-config](https://github.com/openabstractions/abstraction-config),
[abstraction-router](https://github.com/openabstractions/abstraction-router),
[abstraction-inference](https://github.com/openabstractions/abstraction-inference),
[abstraction-job](https://github.com/openabstractions/abstraction-job),
[abstraction-storage](https://github.com/openabstractions/abstraction-storage),
[abstraction-asks](https://github.com/openabstractions/abstraction-asks),
[abstraction-rights](https://github.com/openabstractions/abstraction-rights),
[abstraction-model](https://github.com/openabstractions/abstraction-model) and
[abstraction-resource](https://github.com/openabstractions/abstraction-resource)
through one shared identity-bound transport
([abstraction-identity](https://github.com/openabstractions/abstraction-identity)).

One layer of [openabstractions](https://github.com/openabstractions/abstractions).
Every layer names one thing local tools rebuild on their own; the name means the
same in each language that implements it, and the conformance scenarios are what
hold an implementation to it.

## Requirements

Go 1.26 or newer. C++17 with CMake 3.16 or newer. Python 3.10 or newer for the
generated protocol package. Rust 2021 edition. Node 18 or newer for the
JavaScript package. Windows integration and CTest runs are exercised most;
RESOLUTION.md's Windows runtime test is the one described end to end.
[Agent adoption and contribution checks](CONTRIBUTING.md).

## Licence

Apache-2.0. See [LICENSE](LICENSE).

## [Application directory](https://openabstractions.github.io/reference.html#concept-facade.applications-rpc) and activation

The runtime keeps a permission-filtered directory of registered applications
and their leased live instances. An operator registers an exact application
manifest. That program announces its workspaces and supported interfaces.
Closing an instance leaves the registered application in the directory. Each
caller sees the applications it is allowed to read.

[`ResolveApplicationsV2`](https://openabstractions.github.io/reference.html#concept-facade.applications-rpc)
binds `abstraction.facade/applications@2` in Go, and its schema generates
clients and dispatchers for every supported language. The runtime serves local
announcements with native program identity; macOS source uses XPC for
[Program](https://openabstractions.github.io/reference.html#concept-identity.listener-program-need)
proof. `Activate` is a separately authorized request for the runtime to start
the registered program and wait for its announcement. Application-specific
calls use their own contract and authorization. [APPLICATIONS.md](APPLICATIONS.md)
holds the contract and limits.

```console
openabstractions applications list --json
openabstractions applications activate <application-name> --json
```

The listing omits executable paths, start guidance and activation recipes.

### Native agent message consent

A kept native agent asks the person for directional access to message another
registered agent through `abstraction.asks/permission@1 Request`, using the
`abstraction.facade/named-agent-message@1` profile. Only the person can answer.
Allow applies the existing exact `application.message` rule on
`app:<receiver>`. The first local `InboxesList` page carries
`InboxPage.needs_permission`: the agents the caller may ask the person to
message. [The consent contract](CONTRACT.md#native-agent-message-consent)
and the compiled profile in [RIGHTS.json](RIGHTS.json) hold the rules.

<!-- BEGIN GENERATED PERMISSION DEFINITIONS -->

## Permission definitions

Generated from the existing compiled catalogue. [RIGHTS.json](RIGHTS.json) contains the complete action/profile records, disclosure, lifecycle, first-use behavior, selector support and finite bundles.

This reference records compiled receiving support; RIGHTS.json names the compilation context. A connected runtime advertises current availability and selector support. These definitions supply no grant.

The Applications directory and its receiving operations are experimental.

| Action | Resource profile | Owning operations | First-use targets | Compiled receiver |
|---|---|---|---|---|
| `abstraction.facade/application.activate` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@2#Activate` | `none` | served in compiled context |
| `abstraction.facade/application.announce` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@2#Announce`, `abstraction.facade/applications@2#Withdraw`, `abstraction.facade/applications@3#DeclareLocalHost` | `none` | served in compiled context |
| `abstraction.facade/application.manage` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@2#Register`, `abstraction.facade/applications@2#Remove`, `abstraction.facade/applications@3#SetActivation` | `none` | served in compiled context |
| `abstraction.facade/application.message` | `abstraction.facade/named-agent-message@1` | `abstraction.facade/messages@1#Send` | One | served in compiled context |
| `abstraction.facade/application.message` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/messages@1#Send` | Legacy `exact` | served in compiled context |
| `abstraction.facade/application.message_full_tools` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/messages@1#Wait` | Legacy `exact` | served in compiled context |
| `abstraction.facade/application.message_interrupt` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/messages@1#InterruptTurn` | `none` | served in compiled context |
| `abstraction.facade/application.message_retain` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/box-chats@1#Open`, `abstraction.facade/box-chats@1#RetainChats` | `none` | served in compiled context |
| `abstraction.facade/application.message_start` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/messages@1#Send` | Legacy `exact` | served in compiled context |
| `abstraction.facade/application.read` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@2#Observe`, `abstraction.facade/applications@3#ObserveLocalHost` | `none` | served in compiled context |
| `abstraction.facade/application.receive` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@2#Register`, `abstraction.facade/applications@3#Register` | Legacy `exact` | served in compiled context |
| `abstraction.facade/application.register_self` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@2#Register` | `none` | served in compiled context |
| `abstraction.facade/command.commit` | `abstraction.facade/app-command@1` | `abstraction.facade/applications@3#Call` | `none` | served in compiled context |
| `abstraction.facade/command.commit` | `abstraction.facade/starter-command@1` | `abstraction.facade/applications@3#Call` | `none` | defined, unserved |
| `abstraction.facade/command.commit` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@3#Call`, `abstraction.facade/applications@3#Activate` | `none` | served in compiled context |
| `abstraction.facade/command.destroy` | `abstraction.facade/app-command@1` | `abstraction.facade/applications@3#Call` | `none` | served in compiled context |
| `abstraction.facade/command.destroy` | `abstraction.facade/starter-command@1` | `abstraction.facade/applications@3#Call` | `none` | defined, unserved |
| `abstraction.facade/command.destroy` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@3#Call`, `abstraction.facade/applications@3#Activate` | `none` | served in compiled context |
| `abstraction.facade/command.edit` | `abstraction.facade/app-command@1` | `abstraction.facade/applications@3#Call` | `none` | served in compiled context |
| `abstraction.facade/command.edit` | `abstraction.facade/kept-application-class@1` | `abstraction.facade/applications@3#Call` | `none` | served in compiled context |
| `abstraction.facade/command.edit` | `abstraction.facade/starter-command@1` | `abstraction.facade/applications@3#Call` | `none` | defined, unserved |
| `abstraction.facade/command.edit` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@3#Call`, `abstraction.facade/applications@3#Activate` | `none` | served in compiled context |
| `abstraction.facade/command.propose` | `abstraction.facade/app-command@1` | `abstraction.facade/applications@3#Call` | `none` | served in compiled context |
| `abstraction.facade/command.propose` | `abstraction.facade/starter-command@1` | `abstraction.facade/applications@3#Call` | `none` | defined, unserved |
| `abstraction.facade/command.propose` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@3#Call`, `abstraction.facade/applications@3#Activate` | Legacy `exact` | served in compiled context |
| `abstraction.facade/command.read` | `abstraction.facade/app-command@1` | `abstraction.facade/applications@3#Call` | `none` | served in compiled context |
| `abstraction.facade/command.read` | `abstraction.facade/starter-command@1` | `abstraction.facade/applications@3#Call` | `none` | defined, unserved |
| `abstraction.facade/command.read` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@3#Call`, `abstraction.facade/applications@3#Activate`, `abstraction.facade/applications@3#Describe`, `abstraction.facade/applications@3#Commands` | Legacy `exact` | served in compiled context |
| `abstraction.facade/command.reveal` | `abstraction.facade/app-command@1` | `abstraction.facade/applications@3#Call` | `none` | served in compiled context |
| `abstraction.facade/command.reveal` | `abstraction.facade/starter-command@1` | `abstraction.facade/applications@3#Call` | `none` | defined, unserved |
| `abstraction.facade/command.reveal` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@3#Call`, `abstraction.facade/applications@3#Activate` | Legacy `exact` | served in compiled context |
| `abstraction.facade/command.send` | `abstraction.facade/app-command@1` | `abstraction.facade/applications@3#Call` | `none` | served in compiled context |
| `abstraction.facade/command.send` | `abstraction.facade/starter-command@1` | `abstraction.facade/applications@3#Call` | `none` | defined, unserved |
| `abstraction.facade/command.send` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@3#Call`, `abstraction.facade/applications@3#Activate` | `none` | served in compiled context |
| `abstraction.facade/command.spend` | `abstraction.facade/app-command@1` | `abstraction.facade/applications@3#Call` | `none` | served in compiled context |
| `abstraction.facade/command.spend` | `abstraction.facade/starter-command@1` | `abstraction.facade/applications@3#Call` | `none` | defined, unserved |
| `abstraction.facade/command.spend` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/applications@3#Call`, `abstraction.facade/applications@3#Activate` | `none` | served in compiled context |
| `abstraction.facade/provider.manage` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/registry@1#Declarations`, `abstraction.facade/registry@1#Declare`, `abstraction.facade/registry@1#Withdraw`, `abstraction.facade/registry@1#Observe`, `abstraction.facade/registry@2#Declarations`, `abstraction.facade/registry@2#Declare`, `abstraction.facade/registry@2#Withdraw`, `abstraction.facade/registry@2#Observe`, `abstraction.facade/registry@2#DeclarationsPinned`, `abstraction.facade/registry@2#DeclarePinned`, `abstraction.facade/registry@2#ReplacePinned`, `abstraction.facade/registry@2#ObservePinned` | `none` | served in compiled context |
| `abstraction.facade/remote.serve` | `abstraction.rights/legacy-exact-string@1` | `abstraction.facade/endpoint@1#Describe`, `abstraction.router/router@1#Models`, `abstraction.router/router@1#Hosts`, `abstraction.inference/chat@1#Start`, `abstraction.inference/chat@1#Observe`, `abstraction.inference/chat@1#Cancel`, `abstraction.inference/embed@1#Embed` | `none` | served in compiled context |

<!-- END GENERATED PERMISSION DEFINITIONS -->

## Status

**Development API**: this page describes the source at this revision; release
qualification is tracked separately.
