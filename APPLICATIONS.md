# Application directory experiment

[`abstraction.facade/applications@2`](https://openabstractions.github.io/reference.html#concept-facade.applications-rpc) is an experimental facade service defined
in `facade.thrift`. OA owns persistent application manifests and short-lived
instance leases. This service reuses the directory, native identity and rights
boundaries needed for application discovery. Evidence for a separate capability remains pending.
On the wire an application manifest is the struct `ApplicationDescriptor`, and
`Application` carries it in its `descriptor` field.

Version 2 carries the `ApplicationEntry.self_registered` field. The published
version 1 record has three fields and refuses unknown fields. This runtime
advertises and serves version 2; a version 1 request receives `unknown_service`
and resolution of that exact older profile reports `incompatible`.

## Authority and lifetime

- `Register` and `Remove` require `abstraction.facade/application.manage` on
  `account`. A program cannot register itself unless the registration default
  is on: a `Register` whose descriptor names the caller's own program is
  decided on `abstraction.facade/application.register_self` on `account`
  instead, which the account-wide `register` default permits for every
  program of the account that has no rule of its own (rights RIGHTS-R22). A
  Block on that program, a script host, or the switch turned off refuses it.
  `application.manage` never covers the caller's own descriptor, and
  `register_self` never covers another program's. A title that reads as
  OpenAbstractions (`applications.ReservedApplicationTitle` in `go/service/applications`) is invalid, reason
  `title`, on both paths; an entry stored earlier keeps loading.
  Registration raises no person question; rights decide it and Apps lists the
  result. `Register` is create-only: the same program registering its name
  again updates the entry and keeps its confirmation when it carries the
  entry's recorded signer or image pin, and any other program, the same path
  holding another image included, meets `conflict` with the entry unchanged.
  On `applications@3` another program registering itself reads `forbidden`
  with reason `program`. Another copy signed by a kept entry's signer asks to
  move the registration: `applied` with reason `move_pending`, and the
  person's Keep decides (CONTRACT FAC-C2).
  A Keep question is raised only when the person acts on that entry in Apps,
  or presses Connect for it in the Panel's Catalog (VISION 2026-10-06, amended
  2026-11-10). The move question is the one exception: the runtime asks it
  when the other copy registers, since a move is the app's own request. A raised question that expires or leaves the Book unanswered is
  asked again at the next runtime start while the entry waits. The person's Set up answer keeps
  the self-registered apps Setup's question named, with provenance `setup`
  (VISION 2026-10-31). Undo of a Setup Keep returns the entry to unconfirmed
  through AskConfirmation. A self-registered entry carries `self_registered`
  until the person answers Keep to the runtime's own native question, asked
  on `AskConfirmation` (asks ASK-R11); readers show it as
  "<title> (added itself)". The question names the program the platform
  proved for the registering connection, by that path rather than the
  descriptor's spelling, and shows the publisher bound from the same
  connection; a Remove blocks that program.
  Remove removes every unconfirmed entry of that program and blocks it from
  registering itself again. A program has one unconfirmed self-registration
  at a time: another one while it awaits the person is `conflict`, reason
  `unconfirmed`. The mark lives in `self-registered.json` beside
  `descriptors.json`, with the id of the question asked for that
  registration, once the person asked it, and the bound program and
  publisher; only the answer to that question
  acts on the entry, after a restart included. After a self-registration
  the runtime writes `application.read` and `application.activate` on
  `app:<name>` for each operator program that has no rule there, why
  `registered by the app`, so the Panel lists and starts it; a Block already
  there stays. Registration grants the registered program no invocation,
  read, announce or activation permission. An application's installer hands
  its manifest to a holder of that permission, the OA Panel, which registers
  it with no question. A registration refused with `conflict` waits in Apps
  as Not connected; its Connect click replaces the named entry through
  `Remove` and `Register`. When the current Panel connection creates an
  entry through `applications@2` `Register`, the runtime checks
  `application.read` and `application.activate` on `app:<name>` for that
  Panel in one add-only Rights edit. It keeps existing rules and removal
  receipts. Updates, repairs and uninstaller removals preserve the Panel's
  read and activate rules. In the 0.9.0 preview, if the app is absent from
  the Panel's list, the Panel reports an unconfirmed uninstall in Activity
  and keeps any waiting request. The separate Messages lifetime ends permits
  to the receiver name when an entry is created or removed. It retires
  matching questions and preserves Blocks and permits for other receiver names.
  The person's confirmed Connect, review or Setup registration can set both
  rules through the Panel's conditional edit. The person can also allow them
  in Permissions. A permission removed before receipts existed, in preview
  .2, stays absent on update of the existing entry. A later fresh installation
  can add it if the app was also removed while on .2. Installation names no app.
  The manifest file is the descriptor's wire
  form; `applications.ParseApplicationDescriptor` (package `go/service/applications`) reads it and
  `applications.ValidApplicationDescriptor` is the one bounds check the service
  applies at `Register`.
- `Announce` and `Withdraw` require `abstraction.facade/application.announce`
  on `app:<name>`, which the account-wide `announce` default permits on every
  `app:<name>` unless the program's own rule or the switch refuses it. The
  connection's account and program must own the manifest. Ownership is
  decided before anything changes: a name another program owns and a name
  nobody registered both answer `forbidden`, and neither touches the entry
  or its activation attempt.
  Its kernel session must match the runtime session; a handle can only renew or
  withdraw within that session.
  Instances receive opaque handles within the current runtime epoch. Handle
  possession conveys no authority. Ownership is at program/account/session granularity.
- `Observe` filters each application using `abstraction.facade/application.read`
  on `app:<name>`. It returns a complete snapshot and rechecks permissions for
  each answer. Hidden application changes do not change a caller's cursor.
- `Activate` requires `abstraction.facade/application.activate` on
  `app:<name>`. Installation grants do not include it. The native connection
  supplies the caller account and program; request fields cannot select a user
  or session.
- Restart retains manifests and expires all presence. Renewal of an earlier
  instance returns `stale`. Observing a prior epoch returns `stale` with a fresh
  complete snapshot. Clients replace their snapshot; incremental continuity is
  never claimed.

Interfaces and contexts are attributed application metadata. They contain no
callable endpoint, launch command or independent grant. Placement `local`
(`scope=local` on the wire) records this directory's provenance. Remote
announcements are unsupported by this service and cannot be relabelled as local. Native identity uses the shared IPC
listener's [Program](https://openabstractions.github.io/reference.html#concept-identity.listener-program-need) proof; the current macOS limitation refuses access.

## Connect is the Keep (architect ruling 2026-11-11)

The ruling. The adopter connector README records the exact example wording under "Catalog connection and update".

Yes, the person's Connect click in the Panel is the Keep, with no second question; the delivery fix and re-ask at start are accepted. Bind the click to the exact bytes and a short window:

1. Expectation record: the Panel's Connect handler writes one record through the operator interface: {app name, program path, SHA-256 pin, expires_at = now + 10 min, single use}. Only a person's click in the Panel window creates it. No public, MCP or agent route can create it; an agent asking to connect an app goes through Asks.
2. Match: when register-self arrives with the same name, the same normalized path and file SHA-256 equal to the pin, inside the window, applications records the entry as kept with decision source panel_connect and consumes the record. Any mismatch (hash, path, name, expired, already used) leaves the entry waiting and raises the AskConfirmation question as your delivery fix does.
3. Tell and Undo (CONV-U1) writes one Activity line saying the application connected to OpenAbstractions. Undo removes only the registration.
4. Every case without a matching expectation uses the plain fallback question asking whether the application may work with OpenAbstractions. It offers Allow and Don't allow, with the unsigned note behind Show details.
5. Existing continuity re-pin for a kept connector stays as is.

Security review: this is a rights change, so it rides the R31 single pass. Checklist: the expectation is creatable only from the Panel's person-driven UI path; the match covers name, path and hash; the record is single-use and expires; a mismatch falls back to the question.

How it is built:

- `ExpectConnect` records the expectation on the operator-only
  `abstraction.applications/operator@1` (architect ruling 2026-11-11, second
  ruling); `applications@3` does not carry it. Admission is the caller's
  same-account Program proof and the operator check narrowed to the Panel
  program, one of the operator programs that is neither a runtime image nor
  the presenter, holding `application.manage`. The runtime holds the record
  in memory for ten minutes; a restart drops it and the person is asked
  instead.
- The Panel calls it only from its Catalog Connect handler, the POST its
  window's Connect button makes, with the connector path and the SHA-256 the
  build's extension pin names for the connector. A connector on disk that
  differs from that pin gets the pinned integration installed again first.
- Every applied own registration through applications@3 runs the match after
  its hold on the image is released, the unchanged re-registration of an
  entry already waiting included. A match takes the record and keeps the entry
  through the same conditional edit a Keep answer makes; a Keep question open
  about it is retired. `connect-kept.json` beside the directory records the
  Keep with decision `panel_connect`, the program and the pin.
- The Panel then reads the entry. Kept: one Activity line with Undo, which
  removes the registration. Waiting: AskConfirmation raises the Keep question.

## An OA upgrade updates a kept integration (architect, 2026-11-12)

The ruling, as the coordinator relayed it: automatic integration update on an
OA upgrade is decided by the owner's decisions of 2026-11-03 (agent
connections update under their first Keep: same source, non-widening, six
bounds) and 2026-11-11 point 4 (a same-source, non-widening connector update
raises no question); the architect confirmed it. An expectation is written for
each integration that is already connected and that OA replaces: {app name,
path, new pinned SHA-256}. It lives until that integration next registers or
until the next OA upgrade, and it is single use. The six bounds: the same app,
account and binding; the same authenticated OA source, refusing a downgrade or
another publisher; no rights wider than kept, a widening update being the
person-only question; a person's disconnect wins; act, tell, Undo, with one
Activity line naming the integration and the OpenAbstractions version that
updated it. Undo restores the previous pinned connector while it is kept. An
app never connected is never connected by an upgrade. The
Catalog's Update button stays for the case the upgrade did not cover.

The adopter connector README names the original Setup owner under "Catalog connection and update".

- The Setup step writes and applies the expectation: the step the installer's
  Finish runs after a core upgrade (`--finish --update`) and the one each
  sign-in runs. It holds the build's integration pin and extension MSI, and it
  runs as the person. An upgrade is a connector pin other than the one the
  Panel's record last saw.
- The expectation is the Panel's per-integration record in Setup's config
  folder. It records the app, connector path, pinned SHA-256 and OA version.
  A later build's pin replaces it; applying it uses it.
- It is written only for the entry kept and turned on at the
  connector's own path (applications@3 state enabled), and only when the
  connector differs from the pin, the pin is no earlier one OA installed, and
  the person did not undo this pin.
- While the application's programs run, its folder is left alone and the expectation
  waits for a later step.
- Applying it installs the pinned MSI (checked by its SHA-256), holds the
  connector against the pinned size and SHA-256, and re-pins the kept entry
  to it as the installing operator (ruling 2026-11-10). The re-pin keeps the
  entry's state, title and grants. A connector that differs from the pin
  after the install is never pinned: the entry stays on its earlier image and
  the Catalog row reads "changed since you connected it".
- The Activity line's Undo installs the integration MSI the update replaced
  and re-pins the kept entry to the connector image it had, by size and
  SHA-256. That build's pin is then left to the Catalog's Update. The update
  records the kept MSI's SHA-256, and Undo installs the MSI only while it
  still hashes to it.

## A kept integration shares the card (architect R35, 2026-11-12)

The owner approved the hold right; the architect ruled how an OA integration
is known. It is known by its image: the entry the person kept, by any route,
whose current image is OA's release pin for it, the connector SHA-256 the
release's integration manifest carries (`adopter_assets.json`
`connector_sha256`). The runtime holds no release manifest. The Panel names
the pin through ExpectConnect, and the runtime records it in
`connect-kept.json` only when the image registering next hashes to it: the
person's Connect click (`panel_connect`), or the installing operator's
re-pin of a kept entry (`installer_update`). Setup's step writes the
`installer_update` record on each integration update and, once, for a kept
integration whose connector already is the pin (the R35 migration: the same
image re-pinned, with the application closed). A never-connected integration gets
nothing. Such an entry's program gets `abstraction.resource/hold` on `card:0`
and `memory`, why "integration keep"; an existing rule, a deny included,
stays. The app's page in the Panel then says "Shares the graphics card with
OpenAbstractions."

The holds last as long as the Keep (review R35). The runtime records each
target when it writes the holds and carries the prior `holds_written` state
through an installer update. Removing a hold in Permissions lasts through
an update and restart. The person's new Keep can write the holds again.
At start, and after a Keep, a Connect, a Remove and a turn on or off, the
runtime retires the "integration keep" permits it wrote for a program that is
no longer a kept integration: the app was removed or turned off, or its
image is no longer the pin. A rule the person set stays, a block included.

## Start log

The directory records each time a registered application becomes present:
the first instance it announces in a local session where none of its
instances is live. Each start carries the application's name, program and
title from its descriptor at that time, the time, and `launched`, true when
this runtime's own activation attempt for the application in that session was
waiting for it. A renewal, a second instance and a withdrawal record nothing.
The record is a fresh announcement, not process lineage; a runtime restart
makes every running application announce again. The log lives in
`starts.json` beside `descriptors.json`, oldest first, at most 256 starts,
each kept seven days; eviction past the bound records the time at or before
which a start may be missing. A failed write keeps the start in memory for
the next one and never refuses the announcement, and an unreadable log
starts empty, complete from the time it was opened.

`ListStarts(cursor, limit)` returns the log newest first, 1..64 starts per
page, to this runtime's operator programs only: the same check that admits
the asks operator (asks ASK-O1). Any other program, another account and a
remote peer get `forbidden`; a cursor is bound to the runtime epoch and the
log's content, and a changed log returns `stale`, restarting from an empty
cursor. The Panel's Activity timeline reads it. Tests:
`serve/application_starts_test.go`.

## Bounds and behavior

The directory holds at most 64 manifests and 128 live instances. A manifest
is at most 8192 JSON-encoded bytes; a presence is at most 2048. Per-field limits
are in the schema. Each presence contains up to 16 interfaces and 32 contexts.
Leases last 1–60 seconds; observation waits 0–30 seconds. The native host caps
frames at 1 MiB and concurrent calls at 64, with a 35-second call budget.
Directory-lock and persistence-lock waits honor cancellation. Synchronous kernel
staging, atomic replacement and sync can outlast that budget; the call waits for
their outcome and never reports cancellation followed by a detached late commit. State
mutations serialize within the service. The shared bounded CAS store persists
manifest additions and removals by synced atomic catalogue replacement.
A concurrent writer changing the root is refused. Failed persistence leaves the in-memory
manifest unchanged. A full directory returns typed `unavailable`.

A caller's changed epoch produces a full snapshot. Lease expiry establishes
absence of fresh presence evidence. Withdrawal, removal and observation never
start, terminate or restart an application. Start guidance is inert text.
Operator installation grants only management authority; applications and readers
need explicit per-application grants.

## Activation

`start_guidance` remains inert attributed text. An optional
`ApplicationActivationRecipe` is operator-registered typed data. It contains
literal arguments, one readiness interface and a 100–30000 ms total bound.
The recipe and the rest of its manifest together remain within the existing
8192-byte encoded manifest limit; it additionally permits at most 64
arguments of 1–4096 bytes each.

Activation first reuses a current manifest-program-bound presence whose
session and claimed interface exactly match the recipe. Otherwise one in-flight
attempt per application starts the registered program once. Concurrent callers join
that attempt. Readiness is a fresh identity-bound announcement with matching
interface metadata; this service does not probe the announced protocol.
The announcement proves the registered program and session. It does not prove
that the announcing process descended from the launch attempt. An already
running matching process can supply the fresh announcement; `started` records
that the platform launcher accepted the recipe, not process lineage.

The runtime launches only from a verified eligible graphical session. Windows
requires the caller and runtime kernel process session IDs to match, then routes
through the same-account desktop shell. Linux requires matching kernel audit
session IDs plus an unelevated process with `XDG_SESSION_ID`, `XDG_RUNTIME_DIR`
and a display or Wayland binding. The macOS applications service still refuses
native callers because its unix peer proof cannot bind a program; its launcher
also requires the current user's Aqua launchd domain. Other or unverified
placements return `forbidden` before authorization or `launch_refused` at the
launcher boundary.

Caller cancellation stops that caller's wait. It never signals the launched
process. A successful start that reaches the readiness deadline remains an
uncertain retained attempt, preventing a later call from silently starting a
duplicate. A later matching announcement is reusable. Removal disables an
in-flight attempt without terminating the application; replacing the manifest
cannot turn the older attempt into readiness for the replacement. The runtime
does not restart an application after process exit, withdrawal or lease expiry.
Executable inspection, platform launch and readiness share the recipe's one
waiting budget. A stalled inspection or launcher retains one uncertain attempt;
at most 64 active or retained attempts exist. Manifest removal without an
attempt releases its generation bookkeeping, bounding churn of unique names.

### Open answers for agents

A stored deny on `application.activate` or on the open verb's class is the
person's Block for that caller. Every `Activate` path answers it with
`forbidden` and reason `blocked`. Reason `rights` remains for a caller without
an activation right and for an agent naming a verb only the person may
answer. `ActivationResult.title` carries the kept application's display name
on every answer about a kept application. The agent gateway's
`oa_applications_open` sentence names the app by that title and tells the
agent what happened and what it can do in its own chat. No sentence sends the
person to a manual step in the Panel.

### The open question stays until answered (architect ruling 2026-11-22)

Ruling 1 of decisions/RULINGS-2026-11-22-review.md, verbatim:

This implements the owner's ruling of 2026-11-22 (backlog/RIGHTS-FLOW.md).

- **Shape:**
  - applications@3 `open`, when it needs an Allow, returns `pending` with the
    question id and an open handle. This is the async ruling's shape.
  - The question stays in the Book until answered, until its deadline (24 h,
    the messages default), or until the requester's enrollment ends.
  - An Allow given later performs that exact open once. The result reaches
    the requester as a note in its inbox, tied to the handle, followed with
    watch. Activity records it.
  - Additive only: a new outcome value is not needed if `pending` exists;
    otherwise add it to the open result, not to a closed enum of a
    published struct.
- **Security review points:**
  1. The deferred effect is bound to the exact original request: requester
     enrollment, target KeepIdentity, verb and class. No substitution.
  2. Everything is rechecked at effect time:
     - the requester is still enrolled;
     - there is no Never, Remove or Block;
     - the target identity still matches. A "Changed since you connected it"
       target is not opened.
  3. Single use: the effect runs once per occurrence, keyed by the
     occurrence id. A lasting Allow writes its rule and runs the effect once.
  4. An expired or withdrawn question performs nothing, even if answered
     late.
  5. Click protection is as for every prompt. An agent's answer under its
     answer rules counts the same as today.
  6. The effect runs as the requester's attribution, never as the person or
     the Panel.

Architect ruling on the open points of ruling 1 (2026-11-22), verbatim:

"(c) Yes. 0.8.1 ships with the Activity row plus describe: describe shows the open handle's state (pending, opened, expired, refused). The inbox note comes in 0.9.0, with (a) and (b).
The 40 s wait is fine as the default, but capped by the caller's own wait_ms when set (timeouts derive from the caller). No lasting Allow: correct for 0.8.1, because P15 (lasting open for kept agents) stays closed until the A6 host relation is proven. When P15 lands, this same question offers Allow · Allow once · Not now. A second open of the same request shares the first handle: confirmed, the same join as ASK-A14. A runtime restart withdraws the question and its parked open: accepted for 0.8.1 as a stated limit, since the agent's next open raises it again. In 0.9.0 the parked effect persists with its Book occurrence, so the question truly stays across restarts, as the owner ruled."

**Implementation (0.8.1).** `Open` answers an `OpenResult`, the
`ActivationResult` with the optional `question` and `handle` (architect ruling
2026-11-23: the published `ActivationResult`, `ActivateRequest` and
`ApplicationsQuery` keep their 0.8.0 shape). The outcome stays `not_ready`
with reason `consent`,
which already meant "the person has not answered yet", so no closed enum
grows. An agent's open of a stopped application waits for the answer while
its call waits, at most 40 s, the wait policy's default, or the caller's own
`OpenRequest.wait_ms` when that is shorter; `Activate` waits the default. `wait_ms` is no part of the
request the receipt and the question bind. When the wait ends first, the
"Open <app>?" question stays in the Book for 24 hours, the open is parked
with the requester's enrollment and image, the target's Keep identity,
manifest digest, revision and program, the verb, its class and its payload,
and `Open` answers with the question id and the open handle. `Activate`
parks the same way and answers its published `not_ready`/`consent`. A second open
of the same request shares that handle. The question's code names the
request body, so an open with another payload raises its own question and
handle (security review 2026-11-22). The question is withdrawn when the
requester's enrollment ends or at 24 hours. A later Allow, given by the
person through the operator, runs every check again and performs the parked
open once, keyed by the question id, starting the application for the
requester's account and starter. A call still waiting on the same question
and the parked open share that one use. The result is an Activity row
attributed to the requester (`applications.open.later`), and `DescribeOpen`
with `open_handle` shows the handle's state to the caller it was given to:
`pending`, `opened` with the instance, `expired` (expired or withdrawn,
nothing performed) or `refused` (Not now, or a recheck refused the open,
with the reason). The open question offers Allow once and Not now; no rule
is written until P15 lands. The inbox note comes in 0.9.0.

**Stated 0.8.1 limit: a runtime restart.** A runtime restart withdraws the
question with its parked open, and forgets the handle's state: the question
key is runtime-bound, and the parked open lives in the runtime's memory. The
agent's next open raises the question again. In 0.9.0 the parked effect
persists with its Book occurrence, so the question stays across restarts.

## Person-kept native agent enrollment (unpublished applications@3)

`ReadAgentEnrollment` and `SetAgentEnrollment` use the existing
`application.manage` operator authority. They accept an existing legacy entry
without promoting it to a signed-manifest registration. An enable request
captures the actual registered native image and admits a separate person-only
agent-Keep question. `pending` reports admission, while `enrolled` requires the
authenticated answer for that exact durable generation. Generic Keep, manifest
content and answerer enrollment supply no agent class. Enrollment grants no
command, messaging or answering permission.

One pending or enrolled record owns a proven account/program's agent class.
A second logical name for that same Rights subject conflicts and names the
existing enrollment for operator navigation. Revocation is conditional on its
current revision and asks no new question. Removal, replacement, disable and
uncertainty fence classification; a stored class never substitutes for current
native proof or the gateway's quiet authority check. Existing native program
identity follows RIGHTS-A3/A5, including same-file-object updates; it introduces
no content-version subject or executable digest policy. Target application
host signed-generation checks remain independently required by FAC-M18.

Observing a replacement file object is read-only and classifies it as having no
agent enrollment. Restoring the original kept object may match the same approval
while its registration and enrollment generations remain current. Explicit
revocation, disable, removal or registration replacement invalidates that
generation; restoring the old object does not restore its approval.

Caller classification uses the existing RIGHTS-A3/A5 proven native Program
subject. On Windows this is the kernel-bound normalized program path with the
identity owner's documented mapped-image/path race ceiling. The current file
key binds the registered image and its approval; it does not prove the bytes or
FileID mapped by the connected process. An older still-running image of that
same proven program path may match when the current registered image matches
the kept approval. FAC-M18 separately retains strict owned target-host
generation checks.

The metadata stays in the existing bounded self-registration owner under the
descriptors CAS. Its finite agent kind remains separate from generic pending
registration. Older writers dropping unfamiliar fields revoke classification;
old generic Keep supplies no new agent evidence. The shared installed gateway
is excluded by the actual MSI runtime/component identity, and installation
ambiguity refuses classification. Other platforms retain explicit unsupported
native ownership. The Apps control and native question copy remain reserved for
the owner's C-59 acceptance. Installed adopter plugin-image equivalence and
per-program launcher artifacts remain separate P-J15 qualification work.

## Owned receiver-start confirmation (unpublished applications@3)

`ConfirmReceiverStart(recipe_digest)` confirms the actual native calling
occurrence of a runtime-admitted headless child for one exact registered
recipe. The digest is exactly64 lowercase hexadecimal SHA256 characters.
It is an equality input, never a transferable invocation token. Applied returns
empty `instance` and `reason`; it starts nothing and proves no receiver readiness.
The runtime separately retains the native child handle, birth or sealed
generation, account/session and owned private channel. The same occurrence may
confirm again while its canonical question/attempt, recipe, enrollment,
person consent and pair reservation remain current. Repetition creates no
start or charge. Missing, expired, revoked, different or uncertain custody
refuses; no new Right is introduced.

The helper requires both this confirmation through its authenticated native
runtime connection and exactly one initialization/start dispatch through the
runtime-owned framed carrier before vendor preflight. A kept executable,
discoverable recipe arguments, parent name or environment value proves no
invocation authority. Public Activate and an ordinary application cannot
manufacture the service's admitted child. Unsupported native ownership or an
older runtime refuses before vendor execution. Darwin retains its sealed
bundle-generation requirement; a standalone image supplies no substitute.

Receiver availability independently requires a genuine current native InboxOpen
for the approved receiver identity, account, session, context and enrollment.
Another eligible occurrence may accept the question. Availability does not
attest a vendor, model or causal process relationship to the launcher child.
Runtime start and program-reported execution remain separate Activity facts.

## Declared model choices (unpublished applications@3)

`Manifest.profiles` optionally carries `SelectionProfiles.entries`: at most16
unique selection-policy names and their known router modalities. Names use the
existing selection grammar `[a-z0-9][a-z0-9_-]{0,63}`. All seven current router
profiles can filter the existing Models chooser. A declaration creates no saved
policy, invocation capability or permission. SelectionPolicyV2 and its existing
operator retain state, actual account/program scope and conditional revisions.

Absence preserves legacy chooser conventions. A present empty entries list
means no chooser. Present entries replace generic conventions for that native
program. Across caller-visible effective registrations of one program, identical
name/profile pairs deduplicate; contradictory modalities for one name make that
key unavailable and disable edits. Distinct names remain separate choices even
for one modality. Directory visibility and precedence remain service-owned.

The Panel receives this metadata through authorized native applications@3
Observe, joins the exact account/program/application identity and current
registration revision, and uses program/name keys for reads, edits and fallback
order. Failed or stale receiving clears declaration controls and never invents
legacy fallback for an uncertain registration. The closed applications@1/@2
records remain unchanged. Older unpublished@3 readers refuse a newly present
profiles member; absent manifests retain their prior bytes. Publication of the
new train includes its matching generated clients and runtime.
