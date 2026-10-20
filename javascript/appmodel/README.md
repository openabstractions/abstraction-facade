# Application-model core for JavaScript

`@openabstractions/facade/appmodel-core` is the JavaScript binding of the shared native
application model (facade [CONTRACT.md](../../CONTRACT.md) "Application
model", FAC-M1 to FAC-M33). An application declares its kinds, commands and
contexts once; an MCP client then reads and drives it over stdio. The facade-owned
C++ component runs the application-local state machine and MCP projection.
JavaScript retains application callbacks, Promises and buffers; it bundles no
framework or MCP SDK. OA identity, registration and permission mediation remain
in their existing service owners.

**Current status — 2026-10-27:** the shared component and callback bindings are
under source qualification. The JavaScript and Python semantic engines have
been replaced by native forwarding; current receiving covers callback scheduling,
retirement and raw buffer projection. The common native corpus owns semantic
scenarios. Panel and adopter package receiving must join the same pinned
component before the migration is complete. This is no installed or published
native-companion availability claim.
The [contract's experimental exit](../../CONTRACT.md#application-model) permits
an upstream maintainer accepting an adapter, or an outside model implementing
from the revised contract and `appmodel.thrift` and passing the scenarios.
These fixtures establish no installed SDK or real-framework application claim.

The facade root and generated-record subpaths remain pure. AppModel loads its
optional facade-owned native package only when used. A missing or unsupported
component reports an explicit unavailable error; it never selects an installed
OA runtime, downloads a binary or falls back to a second JavaScript engine.
The normal package family is `@openabstractions/facade-native-<os>-<cpu>`;
platform delivery is qualified separately. An explicit `native` object is a
deliberate source-fixture override, not an automatic discovery path.

```js
import {createAppModel, serveStdio} from '@openabstractions/facade/appmodel-core';

const app = createAppModel({instance: 'i1', extensions: ['undo', 'proposal']});
app.kind({name: 'node', schema: nodeSchema, fields: {api_key: 'secret'}});
app.command({
  name: 'node.set_widget', class: 'edit', input: setWidgetSchema, proposable: true, undoable: true,
  propose: (args) => `Set ${args.widget} to ${args.value}`,
  apply: (args) => graph.setWidget(args),           // returns {effects, undo}
});
const workflow = app.context({context: 'w1', title: 'Workflow', read: () => graph.snapshot()});
store.subscribe(() => workflow.commit());           // one commit point per framework transaction
serveStdio(app, {name: 'comfyui', version: '1.0.0'});
```

## What the core does

A `propose` handler returns its plain summary or `{outcome, reason}` with one
of `invalid`, `not_found`, `conflict`, `unsupported` and `exhausted`. A refusal
records no proposal. Collections name held entities of their declared kind;
their parent is empty or a held entity (FAC-M7).

- **Registry.** `kind`, `command` and `context` declare the blocks. A command
  whose flags its class does not allow throws a `TypeError` whose message is
  the reason the gateway gives the same served description, for example
  `undoable:prompt.queue` (FAC-M9, FAC-M17). `withdrawCommand` and
  `withdrawKind` remove what a component declared when it goes away, and
  `context.close()` withdraws a context. `onRegistry` and `onUpdate` tell a
  listener that the declarations, the open contexts or one context's state
  changed.
- **Commit points.** `context.commit()` reads the context through its `read`
  function and advances the revision once when the projection changed
  (FAC-M3). Each commit point is a step of its own. A step belongs to an
  agent's call when the call's apply commits it: through `call.commit()`,
  where `call` is the apply's second argument, through a commit point in the
  apply's synchronous part, or through the core's commit after the apply. A
  step committed otherwise is the person's, also while an apply awaits; an
  apply that writes state after an `await` commits through `call.commit()`.
  `context.replace()` starts a new epoch (FAC-M2).
- **Changes.** Each step is one `Change` whose patch is RFC 6902 over the
  projection (FAC-M5, FAC-M7); `app_changes` waits for one under watch's rules
  (FAC-M6).
- **Proposals.** `context.pending`, `onProposals`, `dismiss` and
  `applyProposal` let the application draw proposals and let the person apply
  one directly (FAC-M10, FAC-M21).
- **Undo groups.** An `apply` of an `undoable` command returns `undo`;
  a changed apply missing that function retains its step and answers
  `unknown` with reason `internal`, without a group. Changed `read` and
  `reveal` calls answer the same defect outcome. A recorded internal unknown
  repeats unchanged; use `app_read` or `app_changes` to reconcile its effect.
  `app_undo` calls it, and `context.reversed(group)` records the person's own
  undo (FAC-M13). A group covers the paths of every step of its call.
- **Jobs.** An `apply` of a `long_running` command returns `job`, a promise of
  its effects; the call answers `accepted` and `app_job` follows it (FAC-M11).
- **Outcomes and bounds.** Every call answers a record of `./appmodel` through
  the generated codec. Idempotency keys are kept per epoch (1024), and
  `snapshot_bytes`, `change_bytes`, `retained_revisions`, `pending_proposals`
  and `calls_in_flight` bound each context (FAC-M11, FAC-M14).
- **MCP over stdio.** `serveStdio` speaks two generations of MCP. A request
  whose `_meta` names protocol version 2026-07-28 follows that revision:
  `server/discover` and one `subscriptions/listen` stream per subscription. Any
  other request follows the `initialize` revisions 2024-11-05 to 2025-11-25:
  `initialize`, `ping`, `resources/subscribe` and `resources/unsubscribe`.
  `initialize` and `server/discover` both carry
  `_meta["org.openabstractions/appmodel"] = {"version": "appmodel@1"}` (FAC-M1).
  Both generations serve `tools/list`, `tools/call` and the `appmodel://`
  resources, and send `notifications/tools/list_changed`,
  `notifications/resources/list_changed` and `notifications/resources/updated`
  (FAC-M15, FAC-M16, FAC-M17). A `resources/read` of a URI that names no open
  context answers each revision's resource-not-found code with
  `{"uri": <uri>}` as data: -32602, which 2026-07-28 requires, and -32002,
  which the `initialize` revisions recommend. A `tools/call` hands the original bytes of its
  `arguments` to the codec, which refuses a repeated member (FAC-M29). The
  `{}` of `app_describe` and `app_contexts` goes through the codec too.

A command call is checked in this order, and the first check that refuses
answers: the arguments decode (`invalid` with the codec's word); the
`ContextRef`'s documented bounds, `context` and `epoch` (`invalid`); the
instance (`stale`); the instance is open (`unavailable`); the context
(`not_found` with reason `context`); the epoch (`stale`); a `propose` naming
a proposal (`invalid` with reason `proposal`, recorded under no key); the
idempotency key (the recorded answer, or `invalid` with reason
`idempotency_key`); `calls_in_flight`; the bounds of `arguments` and
`idempotency_key` (`invalid` with the member's name); the mode
(`unsupported`, or `invalid` with reason `proposal` for a `propose` command);
the required members; the arguments against `input_schema`, skipped only for
an apply naming a proposal; the named proposal (`not_found`, `invalid`,
`conflict`); `expected_revision` (`conflict`, which also ends a named
proposal); then the effect. `app_undo` checks the same `ContextRef` steps,
the key and `calls_in_flight`, then the extension `undo`; a read checks the
`ContextRef` steps, its own bounds, then `calls_in_flight`. `instance` and
`expected_revision` have no documented byte bound, so a long one reads
`stale` or `conflict`. An undo group's paths are the projection paths its
call's steps changed, recursing through objects with an array as one value;
`app_undo` reads `conflict` when another step committed after the call's
first step changed one of them, the same path or one inside the other.
`app_job` checks its instance (`stale`), the open application
(`unavailable`) and then the job (`not_found`). `app_read` checks a
cursor's form (`invalid`), its revision (`conflict`), the named entities
(`not_found` with reason `entity`) and then its position, where a cursor at
or past the read's end reads `invalid`. A page's size is its encoded bytes,
its own cursor included, and a whole read orders entities by id, collections
by parent and kind and selections by view, comparing code points. An apply,
undo or propose function that throws answers `unknown` with reason
`internal`. A propose summary outside 1..1024 bytes, an apply outcome other
than `invalid`, `not_found`, `conflict`, `unsupported` and `exhausted`,
and a job from a command that is not `long_running` answer the
same; a step the apply committed stays. Both cores pass `session.json`,
`edges.json` and `answers.json` in `testdata/appmodel`.

The core checks these JSON Schema keywords in `input_schema` and a kind's
`schema`: `type`, `enum`, `const`, `properties`, `required`,
`additionalProperties`, `items`, `minimum`, `maximum`, `minLength`,
`maxLength`, `minItems` and `maxItems`.

## Tests

From `javascript/`: `node --test "appmodel/test/*.test.mjs"`. The scripted
session in [testdata/appmodel](../../testdata/appmodel/) is the one the
Python core also runs (UB1), and `edges.json` and `answers.json` there run
on the same harness.
The envelope check and the binding tools' input schemas are compared with the
JSON Schema `idl/gen` generates; both skip with their reason when Go is not
installed.
