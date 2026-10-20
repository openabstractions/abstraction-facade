# Python resolved capability clients

*For Python applications.*

Install status: source only until the packages are published to PyPI. See
[Install from source](#install-from-source).

Python clients resolve logging, configuration and durable work through generated
interfaces over `abstraction.ipc`. An operator configures a shared-library path or
prefix. [`Machine()`](https://openabstractions.github.io/reference.html#concept-facade.machine-client) selects the installed runtime's program and account through
the shared native library and verifies that identity at resolver and provider
connections. `ABSTRACTION_RUNTIME_ENDPOINT` changes the connection location while
preserving installation trust. Services retain their private state.

Explicit endpoints support deliberately configured providers. Supply
`server=ServerExpectation(...)` with independently configured program/account
evidence. Endpoint-only construction retains unverified compatibility behavior.
An optional `provider_trust(reference)` selects independently configured trust
for providers in other executables. Catalogue labels carry no identity authority.

```python
import logging
from abstraction.facade.client import Machine
from abstraction.logging.handler import ServiceHandler

handler = ServiceHandler(Machine().resolve_logging_sink(), program="my-app")
logging.getLogger().addHandler(handler)
logging.getLogger("my-app").warning("disk %s nearly full", "D:")
```

`resolve_logging_sink` checks the returned capability, exact contract, requested guarantees
(a guarantee is a contract-specific promise; see the [reference vocabulary](https://openabstractions.org/reference.html#vocabulary)),
scope, endpoint and transport before binding. Every resolve call that yields no
service raises `ResolutionError`. Its `status` is the resolver's refusal, a
validation refusal, or `runtime_unavailable` when no runtime could be selected or
reached. `capability`, `contract` and `looked_for` (the installed runtime or the
explicit endpoint) name the request, and `__cause__` holds the transport error.
The caller's own cancellation remains a `FrameError`. Only local
`oa-framed-local@1` references are supported. A selected client keeps its
endpoint and waiting policy, and a failed call is neither reselected nor
replayed. Write completion confirms local transport submission.

For a development runtime, `select_development(program, endpoint="", library=None)`
pairs the explicit endpoint (or `ABSTRACTION_RUNTIME_ENDPOINT`) with the absolute
program and the shared native current-process principal. Missing endpoint or
relative program refuses before native loading. This path uses a supplied
`Library`, the client's bundled library, or explicit native-library configuration;
it performs no installation-registry lookup, runtime connection or activation.

## Ask a model

```python
import sys
import time

import abstraction.inference.api as api
from abstraction.facade.client import Machine

machine = Machine(deadline=time.monotonic() + 30)
chat = machine.resolve_inference_chat()
reply = chat.complete(api.Request(
    model=sys.argv[1],  # the model to ask
    messages=[api.Message(role=api.Role.USER, parts=[
        api.Part(kind=api.PartKind.TEXT, text="Say hello in five words."),
    ])],
))
if reply.outcome != api.ReplyOutcome.COMPLETED:
    raise SystemExit(f"chat {reply.outcome.value}: {reply.reason}")
print("".join(part.text for part in reply.message.parts))
```

`complete` starts the request, follows it to its end and returns the reply;
`stream` yields the same reply in pieces. A download with progress is in
[the job client's README](https://github.com/openabstractions/abstraction-job/blob/main/py/README.md).

## Naming the provider that served you

`machine.resolve_service(contract)` binds one exact versioned contract identity
and returns a [`Binding`](https://openabstractions.github.io/reference.html#concept-facade.service-binding). `binding.reference` names the provider that answered,
read-only, so an application can say which provider served it (CONTRACT.md
`FAC-B4`). It is the resolver's [`ServiceReference`](https://openabstractions.github.io/reference.html#concept-facade.service-reference): `provider`, `capability`,
`contract`, `guarantees`, `scope`, `transport` and `endpoint`. Each read returns
an independent copy, and the reference grants nothing.
`reference(client)` reads the same reference from a capability client the
facade built, and returns `None` for a client built any other way.

```python
from abstraction.facade import Scope
from abstraction.facade.client import Machine, reference
from abstraction.storage.content.client import Client

binding = Machine().resolve_service("abstraction.storage/content-reader@1", scope=Scope.LOCAL)
reader = Client(binding)
print("reused from", reference(reader).provider)
```

The caller can pass a shared cancellation signal. A fixed deadline includes time
between resolution and use; create another Machine for a later budget. Default
bindings use fresh per-call timeouts. The consumer supplies no identity claims;
the production receiving boundary establishes caller evidence.

Default resolution may request cold-runtime activation only after native
`OPEN_IO_ERROR` proves an initial open failed before a protocol write attempt.
Other I/O failures, including zero confirmed payload bytes, never authorize
activation or replay. Older native libraries supply no open-phase proof.

`machine.resolve_applications_v2()` binds the experimental local application
directory using the same verified transport. Its generated client provides
`observe`, `announce`, `withdraw` and explicit `activate` calls. The operator
must register the application and grant the relevant actions first. Announcements
are attributed to the calling executable, account and session. An interpreter
process is identified at that executable's granularity. Use a sufficient per-call
timeout, such as `Machine(timeout=35)`, when waiting for a bounded activation.
See [the application profile](../APPLICATIONS.md) for authority and lease rules.

## Install from source

The packages install from source until they are published to PyPI. On Windows
with the OpenAbstractions runtime installed, the client loads the runtime's own
`abstraction_ipc.dll`, and no native build step is needed. Requirements: Python
3.10 or newer and Git.

Clone the repositories side by side:

```powershell
foreach ($r in "identity","rights","router","download","job","logging","inference","facade") {
  git clone "https://github.com/openabstractions/abstraction-$r"
}
```

From their parent folder, create a virtual environment and install the
packages into it:

```powershell
py -3.12 -m venv .venv
.venv\Scripts\python -m pip install ./abstraction-identity/py ./abstraction-rights/py ./abstraction-router/py ./abstraction-download/py ./abstraction-job/py ./abstraction-logging/py ./abstraction-inference/py "./abstraction-facade/py[logging]"
.venv\Scripts\python app.py
```

This set covers the logging and chat examples above. The facade package
depends on the identity, rights, router and download packages. Its `logging`,
`config`, `jobs` and `storage` extras name the capability packages you use;
install each named package from its own repository's `py` folder in the same
command. The inference package also needs the job package.

On Linux and macOS, the client needs the native IPC library built from
`abstraction-identity/cpp`. Point `ABSTRACTION_IPC_PREFIX` or
`ABSTRACTION_IPC_LIBRARY` at the built library.

`resolve_config_reader` and `resolve_config_editor` bind the generated ConfigReader and
ConfigEditor. They preserve the same resolver validation, fixed endpoint and
waiting policy. See the config layer's [Python README](https://github.com/openabstractions/abstraction-config/blob/main/py/README.md) for explicit run overrides and
revision conflicts.

Durable work uses `resolve_job_acceptance`, `resolve_job_operations` and the separate
`resolve_job_inventory` binding. See the job layer's [Python README](https://github.com/openabstractions/abstraction-job/blob/main/py/README.md) for caller-retained
recovery information, validated receipts, copy_result partial failures and
with_waiting policy. These clients never rediscover accepted work automatically.
`restore_jobs(machine, endpoint, owner, required_guarantees=...)` verifies retained work against the
current installed runtime and its persisted logical owner. Explicit restoration
uses `Jobs.restore(..., server=expectation)`. Waiting-policy copies retain trust.

`Jobs.submit_set(job_set)` admits every member of a set or none, each member
carrying the binding's required guarantees, and validates one receipt per
member (abstraction-job JOB-Y2). `Jobs.children(parent, cursor)` lists an
operation's direct children, and `Jobs.tree(identity)` observes an operation
with its descendants and their rolled-up progress (JOB-Y6, JOB-Y7). An older
runtime answers these with `unknown_method`.
