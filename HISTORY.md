# History: abstraction-facade

## 0.8.1 Published shapes kept: Standings, Open and DescribeOpen

Architect ruling 2026-11-23 (`decisions/RULING-2026-11-23-081-wire-compat.md`).
The 0.8.1 candidate grew closed records that published 0.8.0 readers refuse:
`DeclarationState.standing` on registry@1 and registry@2,
`ActivateRequest.wait_ms`, `ActivationResult.question` and `handle`, and
`appmodel.ApplicationsQuery.open_handle` on applications@3. Each record is
back in its 0.8.0 shape, and the new members move to new methods (CONV-V1
allows a method in a published version). registry@2 gains `Standings`, which
returns a `ProviderStanding` per declaration. applications@3 gains `Open`,
whose `OpenRequest` carries `wait_ms` and whose `OpenResult` carries
`question` and `handle`, and `DescribeOpen`, which reads an open handle with
`appmodel.OpenHandleQuery`. `Activate` keeps its published answer; an open
it leaves waiting still parks, and its caller learns the handle through
`Open`. The new result records accept unknown members. A client calling a
new method on a runtime before it reads unknown_method and uses the
published method. The two sections below describe the members as first
added; their wire places are the ones in this section.

## 0.8.1 DeclarationState standing

`DeclarationState` gains `standing: optional ProductStanding` (`product` |
`third_party`), which the runtime computes once for every listed declaration
(FAC-R9, architect ruling 2026-11-22 (1), A-SEC6). `product` needs the
declared program's product standing and a name the product's component table
lists for that program; `declared_by` and the registration's source grant
nothing. An absent `standing` reads as `third_party`. The field is additive
and omitted when absent; a client built before it refuses a listing that
carries it, and the Panel and the runtime ship in one installer.

The declarer amendment (architect ruling 2026-11-22,
`decisions/RULING-2026-11-22-A-SEC6-declarer.md`) adds the second way to
`product`: a recorded declarer the component table lists for the name. A
declaration that differs from the installation's otherwise reads
`third_party`, since its arguments choose what a shipped program runs.
Setup declares the model host's `modelhost` and `pytorch` through the
Panel's registry client (option (a) of the follow-up ruling); `models host`
plans those edits with `--plan`.

## 0.8.0 MachineControl annotations

The additive, unpublished `abstraction.facade/machines@1` declares its phase and
scope enums as action-driving readers, bounds its structural string arguments
and refuses control characters. Invalid argument structure returns `bad_value`
before the native handler. StartOffer, Enter, Cancel and Remove declare domain
effect idempotence: exact operation identity and arguments retain the existing
operation, and conditional removal retains its revision guard. Replies may
change as the operation progresses. These traits supply no automatic retry or
immutable keyed receipt. Observe and List retain their readonly traits.

The normal Go, JavaScript and Rust bindings and machine schema reference are
regenerated together. Unshipped clients need regeneration and rebuild; valid
method/field numbers, types, enum values and JSON shape remain unchanged.
The published normal Facade Go0.7 baseline has no MachineControl service.

## 0.8.0 explicit remote leaf pin

The published `registry@1` [RemoteTrust](https://openabstractions.github.io/reference.html#concept-facade.registry-remote-trust) keeps its five-field closed shape.
Published go-core0.4.1 registry@2 wrappers keep their two-field closed shapes.
Additive DeclarePinned/ReplacePinned/DeclarationsPinned/ObservePinned methods
use new PinnedDeclaration/State/List/Observation records carrying optional
`remote_server_key_sha256`, with length 64. A remote edit requires lowercase
hexadecimal SHA-256 of the server leaf's DER SubjectPublicKeyInfo; native/HTTP
edits omit it. Pinless V1/V2 remote Declare refuses before side effects.
Pinned methods have no old-method fallback. ReplacePinned conditionally changes
an enabled operator record in one generation, preserving source authority and
invalidating prior readiness; write uncertainty requires reread. Installed,
product and disabled records cannot be replaced. Old CA-only
records remain visible and withdrawable, and require an explicit pin before
connecting. One stored remote trust record owns the pin and generation.
The constraint adds structure refusal `bad_value` at position 11;
document refusal `trailing_bytes` moves to position 12 to retain stage order.

Linked from [CONTRACT.md](CONTRACT.md)'s "Reading this page."

## Superseded ids

- **`ENDPOINT-1`..`ENDPOINT-3`** and the dated **`FAC-R (2026-09-22)`**
  became `FAC-B1`..`FAC-B4` (binding): the resolved endpoint is the binding
  (`reference.html:49`).
- **`REG-1`..`REG-8`** became `FAC-R1`..`FAC-R8` (registry). `REG-8`, which
  was defined mid-paragraph inside `REG-2`'s text, is now its own rule,
  `FAC-R8`, positioned after `FAC-R7`.

  Per `research/vocabulary/RENAME-PLAN.md`'s facade step 1 and
  `research/vocabulary/DECISION.md` S3/S4/S12. `ENDPOINT`, dated `FAC-R` and
  `REG` are retired and never reused. Ids carry no dates from this release
  on.

  The dated `FAC-R (2026-09-22)` became [FAC-B4], the resolved reference.

| retired | now | rule |
| --- | --- | --- |
| `ENDPOINT-1` | [FAC-B1] | a generated dispatcher describes its service |
| `ENDPOINT-2` | [FAC-B2] | `program` and `version` are the provider's own words |
| `ENDPOINT-3` | [FAC-B3] | an endpoint built before the service answers unknown |
| `REG-1` | [FAC-R1] | registration file |
| `REG-2` | [FAC-R2] | local providers |
| `REG-3` | [FAC-R3] | resource acceptance |
| `REG-4` | [FAC-R4] | remote runtimes |
| `REG-5` | [FAC-R5] | registry admission |
| `REG-6` | [FAC-R6] | roles |
| `REG-7` | [FAC-R7] | reading registrations |
| `REG-8` | [FAC-R8] | activation |

### Inherited handles, 2026-10-01

A provider host lends a model's memory section to the engine it launches by
handle inheritance (VISION 2026-10-01;
`research/model-locators/MEMORY-LENDING.md` §3, §9 step 2). The research
prototype passed the handle through `os/exec` and assigned the job after the
child started; `supervision` now carries the handle and keeps the atomic job
assignment.

| id | before | now |
| --- | --- | --- |
| FAC-P1 | none; a supervised child inherited its three standard handles only | binding: `Options.Inherit` names further inheritable handles, joined to the one handle list; anything else is refused with `ErrInherit` before a job or process exists |
| FAC-P2 | none; `Wait` returned the parent's exit code alone | binding: `Process.Exit` reports the code and its exception status, run time, stop, the job's memory peaks and limit, a limit refusal from the job's completion port (or inferred from the peak) and abnormal member exits; modelhost logs it per engine (MODELHOST-E1) after a PyTorch engine ended with no trace (`research/live-runs/2026-10-02.md`, torch-live) |

### A declared card's wake lease, 2026-10-02

A video provider declared with `provider add` could name no card, so its
program got neither `hold` on `card:0` nor on `awake`, and modelhost's GPU
fault guard was refused the wake lease at every video start
(`research/live-runs/2026-10-02.md`, phase 2 finding 3). The registry already
wrote both rules for a declared card; the rule text named only the card.

| id | before | now |
| --- | --- | --- |
| FAC-R3 | `card:<n>` takes `abstraction.resource/hold` on the card | the card and `awake`; `provider add --card <n>` names one |

### Bundles and paired outputs, 2026-10-02

An application's first video job through the runtime needed six rules, each
learnt from a separate refusal (`research/live-runs/2026-10-02.md`, phase 2
finding 4). The coordinator decided: a video output profile, one combined
refusal that admits every first-use question at once, output pairing that
reaches only the program's own results, and an inference bundle that adds
job submission and the output pairs it names. `go/grants` gained
`PairedOutput` and `Paired` (an answer on `content.write` for
`output:image` or `output:video` also writes `content.read`), and the
`inference` bundle gained `acceptance.submit` and `For.Outputs`. No rule id
of this contract changed; inference INF-S7 and INF-V4 state the behaviour.

The review of that change found the inference bundle's `acceptance.submit`
on the acceptance contract let the program queue URL downloads too.
Submission is now decided per kind (job JOB-A13): `runtime.JobPolicyFromRights`
decides the acceptance contract first and, without a rule there, the
submission's `job:<kind>` (`JobKindResource`); the inference bundle writes
`job:inference` and the downloads bundle `job:download`.

An explicit deny now wins (`research/wake-and-inference-rights/REPORT.md`
recommendation 6): under a permit on the acceptance contract,
`JobPolicyFromRights` still reads the kind's rule, through
`runtime.QuietDecider` where the host has one so the read asks nothing, and a
deny there refuses that kind.

`grants.OutputProfileResources` gained `output:speech`
(`research/wake-and-inference-rights/REPORT.md` recommendation 7): one
answer on `content.write` for speech output also writes `content.read`, as
for image and video. The runtime now asks it for a synchronous `speech@1` or
`image@1` call as well as for a job. `grants.OutputProfiles` gained
`speech` too, so `rights grant --for inference --output speech` writes the
same pair, whose read reaches only the program's own results.

### A launched provider learns the runtime's endpoints, 2026-10-02

The live walkthrough of 2026-10-02 (D8) declared a model host's lease
endpoint as `<runtime endpoint>-resource-table`, which an isolated runtime
does not serve, and the application saw only `engine:unavailable`.
Coordinator's decision: the runtime names its own services to the children
it launches, and a declaration carries an endpoint only as an override.
serve's `providerEnvironment`; `openabstractions models host` declares no
`--resource-endpoint` unless given one and drops one an earlier version
derived.

| id | before | now |
| --- | --- | --- |
| FAC-R8 | a launched child gets the runtime's environment unchanged | it also gets the resource, log, config and router endpoints, and the runtime endpoint when not the installed one, in the variables their clients read; a declared argument overrides |
| FAC-R8 | (same day, review) an endpoint variable the runtime does not set was inherited from the runtime's parent | the child gets none of the five the runtime does not set: no `ABSTRACTION_RUNTIME_ENDPOINT` from an installed runtime, none of the five under XPC; every other variable passes through |

### The application model's edit pass before the blind rerun, 2026-10-21

The TypeScript core (U-3) and `testdata/appmodel` settled cases the
application-model rules left open. The coordinator's decisions D1 to D8 of
2026-10-21 wrote them into the rules, each from the core's behaviour where it
was sound and otherwise from the existing outcome words. Every FAC-M id keeps
its meaning. Where a core differs from the rule, TODO.md carries the core's
correction under "0.8.0 wave 8: the application-model contract edit pass".

| id | before | now |
| --- | --- | --- |
| FAC-M1 | the version `_meta` in the `initialize` response | also in the `server/discover` response (D4) |
| FAC-M5 | a page fits `snapshot_bytes`; an entity larger than a page reads `exhausted` | the measure is the codec's encoded `ContextSnapshot`; an entity reads `exhausted` only when a page holding it alone does not fit, and one that fits only there opens the next page; collections and selections that alone do not fit read `exhausted`; a cursor the context does not issue reads `invalid` with reason `cursor` (D8) |
| FAC-M6 | `ChangeBatch` members for outcomes other than `page` unstated | for a resolved context, the request's `ContextRef`; `gap`, `invalid` and `exhausted` with the current revision, `gap` with reason `after_revision`; `stale`, `not_found` and `unavailable` with an empty revision; an `invalid` from the `ContextRef`'s own bounds with an empty revision; the gateway's own answers as FAC-M32 states (D8) |
| FAC-M7 | a new collection is an `add` of the parent, then an `add` of the array | one `add` holding the new member's whole value, as the scenario and RFC 6902 practice write it (D6) |
| FAC-M9 | check order of a command call unstated; "no layer enforces" `targets` | the order: a `propose` naming a proposal, the mode, the required members, `input_schema`, the named proposal, `expected_revision` (D1); a core and the gateway refuse an undeclared `targets` kind, and calls are checked against `input_schema` and FAC-M5 alone (D8) |
| FAC-M10 | a `propose` naming a proposal unstated | reads `invalid` with reason `proposal`, changes nothing and records no key (D2); the named proposal's checks in order |
| FAC-M11 | the epoch first, the key next; `not_found` for a context unlisted | the `ContextRef` bounds, the epoch, the key, `calls_in_flight`, the other bounds in the record's field order, then the call's own checks (D7); an unknown context reads `not_found` with reason `context` (D5) |
| FAC-M13 | a group's paths unstated | the projection paths whose values its step changed, recursing through objects with an array as one value; a person's step between the call's first and last step counts as a later step (D3) |
| FAC-M15 | one MCP revision named per construct; JSON-RPC errors MCP's | two generations picked per request; `resources/read` of an unknown context answers -32602 on 2026-07-28 and -32002 on the `initialize` revisions, with `data` `{"uri"}` (D4) |
| FAC-M17 | "the first defect in the description's order"; the manifest's shape and a removed command unstated | the defect order (decode, version, then each command's kind, targets and flags); one `CommandDeclaration` with distinct `<kind>.<verb>` names; a removed command reads `forbidden` with reason `manifest:<name>` after one Activity line (D8) |
| FAC-M22 | a listing during a rights outage unstated | every query answers `unavailable` with reason `rights` and no applications (D8) |
| FAC-M23 | an agent application without `clientInfo` unstated | shows as the proven program alone (D8) |
| FAC-M24 | the scenario found no key text in the log; the record's class for mode `propose` differed from `CallRecord`'s doc | the record holds the key's text; the class is the decided one, `propose` for mode `propose`; `client_label`, undecoded members and `result_digest` stated (D8) |
| FAC-M31 | how lines count unstated | physical lines of the source files, comments and type declarations included (D8) |
| FAC-M32 | a JSON-RPC error answer at step 10 unstated | `unknown` for a command call or `app_undo`, `unavailable` for the rest, with reason `answer:<code>`; the gateway's own answers carry an empty revision (D8) |

### The application model's second settlement, 2026-10-21

The review of the composed cores (`w8-appmodel` at `b1d86d1b0`, 21 findings)
and a second outside implementer, who read the section without
`appmodel.thrift` (57 questions), left cases the text did not decide. The
coordinator's settling principles of 2026-10-21 decided them: orders defined
over values; the current revision on every read answer whose context
resolves; the text stating what both cores and the shared data already do;
where the cores differ, the reading that matches the existing rules, with a
task for the other core; two line budgets per core; MCP features neither core
builds moved to "Not built"; the update notification's payload and triggers;
one reason word for a throwing application function; and a classification of
every finding and question. Every FAC-M id keeps its meaning. The cores'
corrections are TODO.md rows under "0.8.0 wave 8: the application-model
contract edit pass", each item tagged with its task id and the findings (F1
to F21) and questions (A1 to A57) it answers.

| id | before | now |
| --- | --- | --- |
| FAC-M3 | one applied command runs in exactly one framework transaction and yields one step; revisions unique within an epoch | each commit point the call reaches and the core's commit after it yields one step of the call's, with at most one undo group over all of them; revisions unique within an instance (both cores agreed) |
| FAC-M5 | entities "in order"; a cursor's checks and the revision of a non-`page` snapshot unstated; the gateway's patch rule matched a whole entity across kinds | entities by id, collections by parent and kind and selections by view, in code-point order, a named read in the request's order; the page measured with its own cursor; the cursor's form, revision, the named entities and the position in that order, `not_found` with reason `entity`; the revision as FAC-M6 states; a whole entity in a patch judged by its own kind; a core drops secret fields from entities and passes effects as the application returns them |
| FAC-M6 | the revision stated per outcome word for a `ChangeBatch`; the notification carried the URI alone, triggers unstated | every `ContextSnapshot` and `ChangeBatch` carries the current revision when its `ContextRef` resolves and an empty one otherwise, the `ContextRef` as decoded; a wait ends at once on an epoch change or a close; the notification carries `subscriptionId` on 2026-07-28 and follows each step, epoch change and close |
| FAC-M9 | a `propose` naming a proposal first among the call's checks; `pending_proposals` unplaced; registration order unstated | the `propose` check moves to FAC-M11 before the key (both cores agreed); `pending_proposals` last; registration refusals `name`, `kind`, `class`, `targets`, `proposable`, `undoable`, `long_running` |
| FAC-M11 | the order for command calls and `app_undo` alone, with `expected_revision` among the bounded members; a throwing handler unstated | the `ContextRef`'s checks with the closed application after the instance (both cores agreed), the order for reads, `app_job`, `app_describe` and `app_contexts`; `expected_revision` unbounded and an unissued one `conflict` (both cores agreed); `app_undo`'s repeat compares `undo_group`; a throwing function reads `unknown` with reason `internal`, CONV-E3's word for a server defect; a finished job repeats its outcome and effects |
| FAC-M12 | `not_found` for an id not held | with reason `entity`, revealing nothing |
| FAC-M13 | paths recurse "through objects"; `app_undo`'s own checks unordered | recursion where both values are objects, an added or removed member one path; the order extension, empty members, `expected_revision`, group, later steps |
| FAC-M14 | "most recently used" undefined | a context is used when it opens, when a call names its current epoch and when its revision steps |
| FAC-M15 | other requests follow the `initialize` revisions; resources, cancellation and `app_undo`'s listing unstated; the tasks extension and the `ui://` view in the table | -32022 for a later unserved version, -32602 without client capabilities, -32601 for a method the request's revision lacks; `supportedVersions`; percent-encoded URIs naming the current epoch; `resources/read` answers the first page; a cancelled call runs to its end; `app_undo` listed with the extension `undo`; the two features moved to "Not built" |
| FAC-M16 | command tools only | binding tools carry their class's hints; `destructiveHint` optional for read-only classes |
| FAC-M17 | the flag list read `undoable`, `proposable`, `long_running` | `proposable`, `undoable`, `long_running`, the reading order |
| FAC-M31 | 1,500 lines for the TypeScript core and 1,200 for the Python core | 1,236 lines for each core's modules and 403 for each MCP binding, each the larger core's lines for that budget at `b1d86d1b0`, before the corrections, plus 10% |

### The application model's third settlement, 2026-10-21

The final review of the second settlement (`w8-appmodel` at `2b7d60c2e`, five
medium and nine low findings) and a third outside run (61 questions) found
five places where the cores answered differently or the text contradicted
MCP. The coordinator's decisions M1 to M5 of 2026-10-21 settled them before an
adopter exercises the binding. The low findings and the open questions are
TODO.md rows under "Application model: after an adopter exercises the
binding", and `research/release-0.8.0/appmodel/blind-r2-questions.md` holds
each question with its reading. Every FAC-M id keeps its meaning.

| id | before | now |
| --- | --- | --- |
| FAC-M4 | a store breaking its kinds unstated; the TypeScript core threw out of the call and the Python core answered -32603 or published the entity | a core checks the state at each commit point; an undeclared kind, an id outside 1..128 bytes or repeated, a label over 256 bytes, properties outside the schema or a collection repeating an id publishes no step, the agent's call answers `unknown` with reason `internal`, and the person's commit point raises (M5) |
| FAC-M9 | registration refusals `name`, `kind`, `class`, `targets` and the flags; the Python core registered a 129th command, a 300-byte title, a 65-byte context name and a 40th context | also `name` for a 129th command, then `title` for a title outside 1..256 bytes or a description over 4096, and `context:<name>` for a context name outside 1..64 bytes or a 33rd open context, the TypeScript core's words (M4) |
| FAC-M11 | an apply answering "an outcome the core's API does not offer" answers `unknown`; the Python core passed `stale`, `forbidden`, `not_permitted`, `refused` and `unavailable` through | an apply refuses with exactly `invalid`, `not_found`, `conflict`, `unsupported` or `exhausted` and its own reason; any other word, `unknown` included, answers `unknown` with reason `internal` and is recorded under its key (M1) |
| FAC-M15 | a cancelled `tools/call` runs to its end and is answered on every revision | it runs to its end and records its answer; on 2026-07-28 the core sends no further message for a cancelled request, as that revision's stdio binding requires, and on the `initialize` revisions it answers, as their cancellation page permits (M3) |
| FAC-M31 | 1,236 and 403 lines, measured at `b1d86d1b0` before the corrections | 1,274 lines for each core's modules and 444 for each MCP binding: the larger core's lines measured at `2b7d60c2e` after the second settlement's corrections (1,158 in the TypeScript modules, 403 in the Python binding), plus 10% rounded up (M2) |

## Reviewed and applied

- `research/reviews/inference-facade-2026-09-23.md` F9 — `Scope` is
  placement. `facade.thrift`'s `Scope`/`Requirements.Scope` stays on the
  wire until `resolver@2` (S13's prose-to-wire table), but FAC-R7's "in
  either scope" now reads "in a per-user or machine-wide install" (D19); the
  bare word "scope" does not otherwise appear in this contract's own prose,
  the field-name citations in FAC-B4 excepted.
- `research/reviews/inference-facade-2026-09-23.md` F10 — rule shape.
  `FAC-R8` (was `REG-8`) is now its own rule after `FAC-R7` instead of
  embedded in `REG-2`'s paragraph. `FAC-R3` (was `REG-3`) states the
  `provider add` permit-rule write once instead of twice. `FAC-R2` (was
  `REG-2`) drops "The runtime binds a local provider by program path" and
  opens with "Every probe calls `endpoint@1` `Describe` over a connection
  requiring the registered program as the server," removing identity's
  `Bind` from a contract whose own `Binding` names the resolved client.
- `research/reviews/router-2026-09-23.md` F9 — checked, not changed. F9
  compares `ROUTE-2` against `INF-R1` and `REG-5` (now `FAC-R5`), which
  already name `abstraction.facade/provider.manage` on resource `account`
  for every registry call; no rule here needed the finding's fix.

## Applied from research/vocabulary/DECISION.md

- D4: `contract` (the `abstraction.x/y@n` string) is `service` in prose;
  the field name `contract` and the literal reason prefix `contract:` stay
  on the wire until `resolver@2` (S13 table). D5's separate "contract" sense
  — this page, and a capability's own rule set — is unchanged and still
  called `contract`.
- D10: registry role values keep their wire spelling; prose now says a
  managed process (`provider`), a model server (`host`), a remote runtime
  (`remote`) — FAC-R6.
- D11/D83: the bare noun "host" is "a model server" or "server" in prose
  throughout the registry rules; the resource string `host:<name>` and the
  field `host.ceiling` stay on the wire, owned by rights, lend and
  inference's own future steps, not this one.
- D15: `Requirements.Placement`/`PlacementLocal` at `resolver@2`; this
  contract's own prose used the word "scope" only in FAC-R7's install-scope
  sense (D19), now "a per-user or machine-wide install".
- D19: "in either scope" (FAC-R7) is "in a per-user or machine-wide
  install".
- D41: the opening paragraph's "the one directory of the programs a runtime
  knows" is now "the one registry of the programs a runtime knows". The
  filesystem folder FAC-R7 reads registration files from is still called a
  directory — a different, ordinary sense of the word, not the registry
  concept D41 renames.
- D42: "declaration" is "registration" and "declare"/"declared" (the verb,
  where it names the act of making a provider known) is "register"/
  "registered" throughout FAC-R1–FAC-R8 and FAC-R2's closing sentence, "A
  program cannot register itself." The wire method `Declare` and the field
  and type names built on `Declaration*` stay until `registry@2` (S13
  table); "declared in facade.thrift", describing where an interface is
  defined, is not this sense and is untouched. "Operator siblings" (FAC-R7,
  twice) is now "the installation's other programs".
- D55: "declaration generation" is "registration's revision" (FAC-R8); "a
  generation's OA endpoint" is "a revision's OA endpoint"; "retained
  generation endpoints" is "retained revision endpoints". The unrelated,
  ordinary-English "before generation" in README.md's caller-echo section
  (code generation) is untouched.

## Dropped as generic boilerplate

The eleven-item "Rule answers" checklist (Outcomes, Retained records,
Failures, Catalogues, Identity fields, Bounds, Unknown members, Entry
points, Duplicate keys, First definition, Reserved words) that closed this
page is gone, matching `abstraction-resource`, `abstraction-rights` and
`abstraction-provider-modelhost`'s own shape conversions. Outcomes and
Bounds became the page's own sections; Retained records and part of
Identity fields (`declared_by` for a `Declare`-written registration) moved
into FAC-R1; Failures' `why`-cause list moved to a paragraph under
Outcomes; Catalogues moved into Bounds; Entry points is now the letter
table; Unknown members, Duplicate keys, First definition and Reserved words
were project-wide invariants repeated on every contract page and are not
restated here.

## Not carried forward here

`RESOLUTION.md` cites this page's old `FAC-R` id ("CONTRACT.md FAC-R") and
uses "contract"/"scope" in the D4/D15 sense in several places; `APPLICATIONS.md`
uses "descriptor" where D69 says "manifest". Both files, and this module's
own generated-language source trees (`go/client`, `cpp`, `py`, `rust`,
`javascript`) and their test and comment citations of `ENDPOINT-*` and
`REG-*`, are outside this change's assignment (WRITES: `CONTRACT.md`, this
page, `README.md`) and are a follow-up.
