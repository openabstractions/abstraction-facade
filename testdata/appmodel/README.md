# Application-model conformance data

The native App Model core's tests read these files (`cpp/CMakeLists.txt`
`appmodel_core_test` and `appmodel_mcp_corpus`).
[CONTRACT.md](../../CONTRACT.md#application-model) "Application model" governs
every expected value.

## session.json (FAC-M30)

`application` declares one instance: its `extensions`, `bounds` (the
`ContextBounds` members), `kinds` (`Kind` with `schema` as JSON and `fields`
as `KindField`s), `commands` (`CommandSpec` with the two schemas as JSON),
one `context`, the initial `entities`, `collections` and `selections`.
A command's `effect.set` states its apply: set `property` of the entity named
by the argument `entity_argument` to the argument `value_argument`, return
effects `{<property>: <value>}`, and offer an undo that restores the earlier
value. With `member`, the property holds an object: the apply sets that
member of it, returns effects `{<property>: {<member>: <value>}}`, and its
undo restores that member alone. Its proposal summary is free text. With
`effect.summary_bytes`, the propose evaluation returns a summary of that
many bytes of `x`. A command's `effect.refuse` states an apply or propose that refuses
with the outcome word in the argument `outcome_argument` and the reason in
the argument `reason_argument`.
With `effect.throw_after_set`, the apply writes the property and throws before
returning. The core's final commit retains the step and its keyed unknown answer.

A harness runs `setup`, then `steps` in order:

- A step with `tool` calls that tool with `arguments`, after replacing every
  string `"$name"` at any depth with the value captured as `name`. The answer
  is read as its wire JSON (member names as `appmodel.thrift` spells them).
  `expect` is the outcome word; `changes`, when present, is the number of
  changes the `ChangeBatch` carries; `capture` maps a name to a dotted path in
  the answer, such as `contexts.0.context`. When present, `reason` is the
  answer's reason word; `revision` is `"current"` when the answer carries
  the context's revision as the core holds it when it answers, which is never
  empty, and `"empty"` when the answer carries an empty revision;
  `entities` lists the ids of the answer's entities in order; and `effects`
  is the answer's `effects`, compared as JSON values.
- A step with `person: "set"` writes `value`, any JSON value, into
  `property` of `entity` and calls one commit point. With `repeat`, it does so `repeat` times, writing
  `value` followed by the count from 1.
- A step with `person: "close"` ends the application; later calls read
  `unavailable`.
- A command tool step with `during` runs those person steps while the apply
  runs. The apply writes its effect and commits it as the call's own step.
  The harness then runs each person step as the person. With `then`
  (`{"property", "value"}`), the apply afterwards writes `value` into
  `property` of the same entity, and the core's commit after the apply
  commits it as the call's step. The undo restores the values the call found
  in both properties.

The outcomes of the tool steps, in order and ignoring setup, equal
`outcomes`. Ids, revisions, summaries and patch bytes are each core's own; a
harness compares outcome words, change counts and the members `reason`,
`revision`, `entities` and `effects` where a step states them. The members above are
the whole step format. A harness refuses any other member of a step, of its
`during` steps or of its `then`, and names that member. Each request and
answer, wrapped as an `Envelope` member, validates against the JSON Schema
that `idl/gen` generates from `appmodel.thrift`.

## edges.json (FAC-M2, FAC-M3, FAC-M9, FAC-M10, FAC-M11, FAC-M13)

The same format and harness as `session.json`, for edge cases. A person step captures nothing, so the file reads the new
revision with `app_read` after one. Setup also captures the context's
`epoch`, so a row can name the context with another instance or name. In
order, the rows pin:

- a call in mode `propose` that names a proposal reads `invalid` (reason
  `proposal`) and changes nothing, so the same proposal still applies, both at
  the proposal's revision and after the revision moved, where the named
  proposal still waits and its own apply then reads `conflict`; the check
  comes before the mode check, so `note.set_color`, which is not proposable,
  reads `invalid` for such a call and not `unsupported`;
- an undo after the person changed a sibling property of the entity the group
  changed answers `applied`: a group's paths are the deepest members whose
  values changed in the projection, recursing where both values are objects,
  with an array and an added or removed member each one path, and a later
  step blocks the group only when it changed one of those paths, a path
  inside one or a path holding one (FAC-M13);
- an undo after the person changed the same property reads `conflict`;
- an apply whose arguments break `input_schema` and whose `expected_revision`
  is stale reads `invalid`: after FAC-M11's checks, which end with a
  `propose` naming a proposal, a command call checks the mode, the required
  members, `input_schema`, the named proposal and then `expected_revision`;
- an apply naming a waiting proposal whose `expected_revision` is stale reads
  `conflict`, and the proposal stops waiting: its next apply reads
  `not_found` (FAC-M10);
- a 65-byte `expected_revision` reads `conflict` and an empty instance reads
  `stale`, since `Invocation` states no bound for the one and `ContextRef`
  none for the other (FAC-M11, FAC-M29);
- a context the instance does not hold reads `not_found` (reason `context`);
- a person's step committed while an apply runs is the person's: the call's
  undo group holds only the paths the call's own steps changed, so an undo
  after the person changed the person's path again answers `applied`, and
  `app_changes` counts the call's step, the person's two and the undo's;
- a person's step committed between the call's first and last step counts as
  a later step for the call's group: it changed a path the call later changed
  too, so the undo reads `conflict`;
- after the application ends, a 65-byte context reads `invalid` and another
  instance `stale` before the closed instance reads `unavailable`: FAC-M11
  checks the `ContextRef`'s bounds first, then the instance, the open
  application, the context and the epoch, then the key, then the other
  bounds.

## answers.json (FAC-M5, FAC-M6, FAC-M11, FAC-M13)

The same format and harness, with rows that compare each answer's reason,
revision, entities and effects beside its outcome. The context holds nodes
`7`, `10` and `n1`, each with an object `sampler` `{"a": 1, "b": 2}`;
kind `node` declares `api_key` secret. In order, the rows pin:

- a whole read carries entities in ascending order of id by Unicode code
  point: `10`, `7`, `n1` (FAC-M5);
- an agent's `node.set_sampler` sets member `a` of node `7`'s `sampler`,
  and its undo answers `applied` after the person changed member `b`: the
  group's path is `/entities/7/properties/sampler/a` (FAC-M13);
- after the person changed member `a` again, the next group's undo reads
  `conflict` with reason `undo_group` (FAC-M13);
- after key `k1` applied, a `propose` naming a proposal under `k1` reads
  `invalid` with reason `proposal`: FAC-M11 checks a `propose` naming a
  proposal before the key;
- an `app_undo` with an empty `expected_revision` naming a group the context
  never issued reads `invalid` with reason `expected_revision`, before its
  group is looked up (FAC-M13);
- `node.set_key` writes the secret `api_key` and answers `applied` with
  effects `{"api_key": "x"}`, as the application returned them: a core
  passes effects unchanged, and the gateway refuses them (FAC-M5);
- a named read of node `n9`, which the epoch does not hold, reads
  `not_found` with reason `entity`; the cursor `xyz` reads `invalid` with
  reason `cursor`; an empty `after_revision` reads `gap`; and `wait_ms`
  30001 reads `invalid` with reason `wait_ms`: each carries the current
  revision (FAC-M5, FAC-M6);
- a context the instance does not hold reads `not_found` with an empty
  revision (FAC-M6);
- a `propose` of `node.set_sampler_wordy`, whose summary is 1025 bytes,
  answers `unknown` with reason `internal` and the current revision: a
  summary outside 1..1024 bytes is an application defect (FAC-M11);
- `node.refuse` answers each of `invalid`, `not_found`, `conflict`,
  `unsupported` and `exhausted` with the application's own reason, and its
  refusal `stale`, a runtime word, answers `unknown` with reason `internal`
  (FAC-M11);
- after the application closed, `app_read`, `app_describe` and an `app_job`
  naming the instance read `unavailable` with reason `closed` and an empty
  revision, and an `app_job` naming another instance reads `stale`, since
  `app_job` checks its instance first (FAC-M11).

## classes.json (FAC-M9, FAC-M10, FAC-M19)

One row per command class and mode: the outcome a core answers and the rights
action the gateway decides the call by. The `about` member states the
fixture each row runs against.

## binding-cases.json

The cases every language binding runs against the built core: the
JavaScript `javascript/appmodel/test/binding-cases.test.mjs` and the Rust
`rust-appmodel-core/tests/binding_cases.rs`. One instance declares `kind`
and the `command`, opens `context` with no entities, and runs each case on
a fresh instance. A case without `handler` checks that the description
names `expect.described`. Otherwise the case calls the command with
`arguments`; the handler `answer` answers with `answer`'s `outcome`,
`reason` and `effects`, `throw` raises in the handler, and `close` closes
the instance inside the handler and then answers with `answer`. `expect`
names the answer's `outcome`, `reason` and `effects`, the arguments the
handler `saw`, a callback `fault` the binding reports as an error, and
that the instance was `closed` and disposes afterwards.
