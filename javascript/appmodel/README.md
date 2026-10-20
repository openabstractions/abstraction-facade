# Application-model core for JavaScript

`@openabstractions/facade/appmodel-core` is the JavaScript binding of the shared native
application model (facade [CONTRACT.md](../../CONTRACT.md) "Application
model", FAC-M1 to FAC-M33). An application declares its kinds, commands and
contexts once; an MCP client then reads and drives it over stdio. The facade-owned
C++ component runs the application-local state machine and MCP projection.
JavaScript keeps the application callbacks, Promises and buffers; it bundles no
framework or MCP SDK. OA identity, registration and permission mediation stay
with their service owners.

The facade root and generated-record subpaths remain pure. AppModel loads the
optional native package `@openabstractions/facade-native-<platform>-<arch>`
only when used. A missing or unsupported component reports an explicit
unavailable error. An explicit `native` option supplies a component for source
fixtures.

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

The core checks each call in the order [CONTRACT.md](../../CONTRACT.md#application-model)
FAC-M11 states, and the first check that refuses answers. An apply, undo or
propose function that throws answers `unknown` with reason `internal`; a step
the apply committed stays.

The core checks these JSON Schema keywords in `input_schema` and a kind's
`schema`: `type`, `enum`, `const`, `properties`, `required`,
`additionalProperties`, `items`, `minimum`, `maximum`, `minLength`,
`maxLength`, `minItems` and `maxItems`.

## Tests

From `javascript/`: `node --test "appmodel/test/*.test.mjs"`. The semantic
scenarios in [testdata/appmodel](../../testdata/appmodel/) run against the
native core from `cpp/`.
