namespace * abstraction.facade.messages
include "../abstraction-rights/rights.thrift"

// Private development service. No published Messages baseline exists.
encoding json {
 escape="minimal"
 indent="2"
 map_keys="utf8-bytes"
 numbers="integer-decimal"
 opaque="verbatim"
 terminator="newline"
 duplicate_keys="refuse"
 depth_limit="64"
}
refusal {
 1: malformed(stage="grammar")
 2: bad_string(stage="grammar")
 3: number_spelling(stage="grammar")
 4: wrong_type(stage="grammar")
 5: depth_exceeded(stage="grammar")
 6: duplicate_key(stage="grammar")
 7: duplicate_field(stage="structure")
 8: unknown_field(stage="structure")
 9: missing_field(stage="structure")
 10: bad_enum(stage="structure")
 11: bad_value(stage="structure")
 12: trailing_bytes(stage="document")
}

enum Kind { 1: note 2: question 3: reply }(unknown="refuse",reader="act")
enum TaskState {
 1: submitted 2: completed 3: canceled 4: failed 5: auth_required 6: rejected
}(unknown="refuse",reader="act")
enum Delivery { 1: queued 2: delivered 3: undelivered }(unknown="refuse",reader="act")
enum UndeliveredReason {
 1: expired 2: refused 3: context_closed 4: receiver_removed 5: peer_removed 6: lost 7: unconfirmed 8: receiver_gone
}(unknown="grant",reader="display")
enum WakeBlocked {
 1: helper_unsigned 2: helper_other_publisher 3: helper_missing 4: wake_failed 5: wake_unsupported
 6: app_closed 7: hop_limit 8: work_not_allowed
}(unknown="grant",reader="display",doc="Why OA cannot wake a chat now, read for display. wake_unsupported: the chat's agent program has no way to start a turn; the message waits in the chat's inbox and the chat reads it at its next turn. app_closed: the app closed right after OA opened it; the message is kept and arrives when the person opens the app. hop_limit: agents had already opened each other as often as one request allows, so OA opens no app for it; the message is kept and arrives when the app is opened. A later successful wake clears these values, which OA keeps per chat. work_not_allowed: the chat's program runs every woken turn with all its own tools, and the person has not let the sender give it work; OA asks the person once, unless the sender is a paired computer, and the message is kept and arrives in the chat's next turn the person starts, or at once when the person allows. OA computes work_not_allowed for each sender.")
enum ChatActivity { 1: idle 2: busy 3: waiting_for_person }(unknown="grant",reader="display",doc="What a chat is doing now, as its own program states it: idle between turns, busy in a turn, waiting_for_person on a question to the person. Read for display; it grants nothing and proves no delivery.")
enum DeliveryObservationOutcome {
 1: observed 2: unknown 3: invalid 4: forbidden 5: unavailable
}(unknown="refuse",reader="act")
struct ObserveDeliveryResult {
 1: required DeliveryObservationOutcome outcome
 2: optional Delivery delivery(omit="absent")
 3: optional UndeliveredReason undelivered(omit="absent")
}(unknown_fields="grant",doc="Body-free observation of one previously accepted delivery. observed carries the actual queued, delivered or undelivered state; undelivered carries its display reason when known. Delivered proves receiving inbox body acknowledgment, never processing or an answer. Other outcomes carry no state. unknown includes a genuinely unavailable acceptance proof; unavailable supplies no authority conclusion. This record supplies no body, locator, permission or retry authority.")
enum Outcome {
 1: sent 2: opened 3: held 4: page 5: gap 6: conflict 7: forbidden
 8: invalid 9: exhausted 10: unavailable 11: unknown 12: ended
}(unknown="refuse",reader="act")
enum View { 1: body 2: headers }(unknown="refuse",reader="act")
enum InboxReach { 1: open 2: queued 3: starts_on_question }(unknown="refuse",reader="act")

struct OriginClaim {
 1: required string namespace(length="64..64",pattern="no_control")
 2: required string application(length="1..64",pattern="no_control")
 3: required string program_label(length="1..256",pattern="no_control")
 4: optional string return_context(length="1..64",omit="zero",pattern="no_control")
}(unknown_fields="refuse",doc="Unverified remote-origin display and receipt-namespace claims. The source runtime derives them from its kept native caller. Namespace partitions receipts only; receiving authority and quotas use the authenticated peer. Contains no path, PID or native handle.")
struct RemoteOrigin {
 1: required string peer_key(length="64..64",pattern="no_control")
 2: required OriginClaim claim
}(unknown_fields="grant",doc="The receiving runtime supplies peer_key from authenticated mTLS evidence; claim remains unverified display/namespace data.")
struct ServiceEvent {
 1: required string service(length="1..128",pattern="no_control")
 2: required string subject(length="1..128",pattern="no_control")
 3: required string state(length="1..32",pattern="no_control")
}(unknown_fields="grant",doc="One service's record for one party: service names the producing service, subject names the thing in that service the record is about, and state is that thing's current state in the service's own words. OpenAbstractions writes every field from the producing service's own record; no app or peer writes one. The party acts through the producing service's own call. A party's inbox holds one record per service and subject, replaced by its newer state.")
struct MessageRef {
 1: required string owner_peer_key(length="64..64",pattern="no_control")
 2: required string message_id(length="1..128",pattern="no_control")
}(unknown_fields="refuse",doc="A peer-qualified canonical locator. It supplies no permission, body access or terminal authority.")
struct InboxQuery {
 1: required string cursor(length="0..256",pattern="no_control")
 2: optional string peer_key(length="64..64",omit="zero",pattern="no_control")
 3: optional string pairing_epoch(length="64..64",omit="zero",pattern="no_control")
 4: optional string receiver(length="1..68",omit="zero",pattern="no_control")
}(unknown_fields="refuse",doc="Local listing omits peer_key and pairing_epoch. A local receiver app:<name> keeps only that app's rows of the listing the caller gets without it. Paired listing requires one exact active peer_key and exact app:<receiver>; both runtimes quietly authorize that target before pagination. Other receivers cannot affect its rows or cursor. Local callers omit pairing_epoch; the source supplies its frozen pairing transcript, which must match the remote leaf's current epoch. Cursor binds native observer, peer, epoch and receiver.")

struct SendRequest {
 1: required string to(length="1..68",pattern="no_control")
 2: required string context(length="1..64",pattern="no_control")
 3: required Kind kind
 4: required string subject(length="0..320")
 5: required string body(length="0..8192")
 6: required string idempotency_key(length="1..128")
 7: required i64 expires_unix_ms
 8: optional string reply_to(length="1..128",omit="zero")
 9: optional string withdraw(length="1..128",omit="zero")
 10: optional i64 answer_by_unix_ms(omit="zero")
 11: optional string peer_key(length="64..64",omit="zero",pattern="no_control")
 12: optional OriginClaim origin(omit="absent")
 13: optional MessageRef reply_reference(omit="absent")
 14: optional MessageRef withdraw_reference(omit="absent")
 16: optional string pairing_epoch(length="64..64",omit="zero",pattern="no_control")
 17: optional bool notify_delivered(omit="absent")
}(unknown_fields="refuse",doc="notify_delivered requests one sender event after the receiving inbox acknowledges the body. Failure reporting is unconditional. A delivery report grants no permission or automatic retry. to is exact app:<registered-agent>; context uses the existing application-context name grammar and may queue before its inbox opens. OA derives the sender from the retained native caller and its owned source inbox. subject is one line of at most80 Unicode scalar values and320 UTF-8 bytes; CR, LF and Unicode line/paragraph separators refuse. Headers sanitize remaining controls and bidi formatting. body is at most8192 UTF-8 bytes. Times are Unix milliseconds; expiry is future and at most7 days. Questions require answer_by_unix_ms no later than expiry. reply_to on a reply names the question answered; on a note it names a local note addressed to the source chat, the note goes back to that note's sender chat and joins its thread. Reply and withdrawal references supply no authority. Text is untrusted agent content.")
struct ChatSendRequest {
 1: required SendRequest request
 2: required string return_context(length="1..64",pattern="no_control")
}(unknown_fields="refuse",doc="Local-only send with a separately declared canonical chat return route. The retained source inbox authorizes sending; return_context must be a current canonical chat route under that same native account, kept program and application. A routing claim supplies no body access. Retain the exact request and route for explicit same-occurrence reconciliation; changed route or content conflicts.")
struct SendResult {
 1: required Outcome outcome
 2: required string message_id(length="0..128",pattern="no_control")
 3: required string context_id(length="0..128",pattern="no_control")
 4: required bool receiver_watching
 5: required bool awaiting_permission
 6: required i64 retry_after_ms
 7: optional MessageRef reference(omit="absent")
 8: optional string reason(length="0..64",omit="zero",pattern="no_control")
 9: optional bool refused(omit="zero")
 10: optional rights.RefusalDetail refusal(omit="absent")
 11: optional string context(length="0..64",omit="zero",pattern="no_control")
 12: optional string chat_title(length="0..800",omit="zero")
 13: optional i64 loop_replies(omit="zero", range="0..1000")
 // Why OA cannot wake the receiving chat now; absent when it can.
 14: optional WakeBlocked wake_blocked(omit="absent")
 // What the receiving chat is doing now; absent when its program states nothing.
 15: optional ChatActivity receiver_activity(omit="absent")
}(unknown_fields="grant",doc="sent means durable keyed acceptance, including a held consent request, and never proves delivery. Equal-key replay returns the original acceptance identity before limits and performs no new delivery, question or budget charge; changed content conflicts. awaiting_permission and receiver_watching are live observations of the original canonical hold and native occurrence, including on replay and content aliases. unavailable means acceptance was proved absent; unknown requires explicit same-key reconciliation. Refusals carry empty ids. refusal carries the Rights-owned detail when the authority decision is known; unavailable proof supplies no invented denied decision. watching requires a current native owning body Wait or an admitted positive-duration headers Wait with current ephemeral native liveness. Zero-wait observation never establishes watching; no durable lease, idle delivery or rearm is implied. A local sent result names the chat it reached: context is the receiving chat context and chat_title its listed title when known. Both are display data and grant no authority. loop_replies is the configured display threshold for forbidden with reason loop and is absent on other results.")
struct PrepareRequest {
 1: required string receiver(length="1..68",pattern="no_control")
 2: required string body(length="1..8192")
 3: optional string context(length="1..64",omit="zero",pattern="no_control")
 4: optional Kind kind(omit="absent")
 5: optional string subject(length="0..320",omit="zero")
 6: optional i64 ttl_ms(omit="zero",range="0..604800000")
 7: optional i64 answer_within_ms(omit="zero",range="0..604800000")
 8: optional string context_title(length="0..800",omit="zero")
}(unknown_fields="refuse",doc="receiver is an exact registered app:<name>, never a friendly alias. Absent kind defaults to question; only question/note prepare. Nonzero durations are at least1000 milliseconds. Absent/zero ttl_ms defaults to600000; answer_within_ms defaults to lifetime for questions and must be absent/zero for notes. Optional context selects an authorized discovered conversation. The native service owns clock, key, bounds and single filtered destination selection. This record supplies no authority.")
struct PrepareResult {
 1: required Outcome outcome
 2: optional SendRequest send_request(omit="absent")
 3: optional string reason(length="0..64",omit="zero",pattern="no_control")
 4: optional list<Inbox> choices(length="0..64",omit="zero")
 5: optional string chat_title(length="0..800",omit="zero")
}(unknown_fields="refuse",doc="page carries exactly one native service-prepared SendRequest for a later explicit Send. chat_title is the listed title of the chat send_request.context names, when known. Other outcomes carry no request. Preparation creates no message, permission, body read, acknowledgment or delivery. Retain this immutable request before explicit Send; uncertain Send reconciliation uses these exact original arguments, never another Prepare.")
struct StopResult {
 1: required Outcome outcome
 2: optional string reason(length="0..64",omit="zero",pattern="no_control")
}(unknown_fields="grant",doc="page means the receiver start this question woke is stopped: its attempt is marked stopped and a running turn is cancelled. conflict means no start of this question is pending or running. Stopping withdraws no permit and changes no message. InterruptTurn's doc states what its outcomes mean.")
struct TurnWakeResult {
 1: required Outcome outcome
 2: optional string reason(length="0..64",omit="zero",pattern="no_control")
}(unknown_fields="grant",doc="page means the caller's current turn now carries the chain of that wake, or none when wake was empty. Other outcomes change nothing.")
enum FullToolsOutcome {
 1: allowed 2: pending 3: not_allowed 4: forbidden 5: invalid 6: unavailable
}(unknown="refuse",reader="act")
struct FullToolsRequest {
 1: required string sender(length="1..68",pattern="no_control")
 2: required string sender_context(length="1..64",pattern="no_control")
 3: required bool ask
}(unknown_fields="refuse",doc="sender is the exact app:<name> of a local agent whose message started a reply-only turn in the caller's chat, and sender_context its chat in that thread. ask raises the person's question when no answer stands; without ask the call only reads. The record supplies no authority.")
struct FullToolsResult {
 1: required FullToolsOutcome outcome
 2: optional i64 until_unix_ms(omit="zero",range="0..9223372036854775807")
 3: optional string question(length="1..128",omit="zero",pattern="no_control")
}(unknown_fields="grant",doc="question is the open Asks question's id, set with pending, which the agent tells the person (decisions/RULING-2026-11-28-s5-promotion.md). allowed means a Rights rule lets this sender chat's messages use the caller's tools in full: the person's Allow for the sender chat or for the sender program, which lasts until the person turns it off or either app is removed. The current runtime leaves until_unix_ms absent. pending means the person's question is open. not_allowed means no answer allows it: never asked, Not now, expired or closed. forbidden means the caller does not own the chat or the two chats share no thread. The answer grants no Messages, Rights or other permission.")
enum ChatOrigin {
 1: desktop
 2: cli
}(unknown="grant",reader="validate")
enum ChatMode {
 1: plan
 2: read_only
 3: default
 4: accept_edits
}(unknown="grant",reader="validate")
struct ChatLaunch {
 1: required string session(length="1..128",pattern="no_control")
 2: required ChatOrigin origin
 3: required string cwd(length="1..4096",pattern="no_control",local="path")
 4: required ChatMode mode
}(unknown_fields="refuse",doc="Per-chat host correlation the native adapter supplies only from the host session it holds: session ID, origin, permission mode and cwd. cwd is the host's own spelling of this chat's working folder on the machine that supplied it. Only the native adapter on that machine interprets it, after rechecking it as an existing local directory with its recorded file identity. A host folder outside these bounds leaves launch absent. These facts carry no sender-selected command, model routing authority, folder discovery or permission grant. Missing host facts leave launch absent. A launch recipe and all authority remain independently owned by registry activation and receiving policy.")
struct ChatBinding {
 1: required string chat_id(length="0..256",pattern="no_control")
 2: optional string chat_title(length="0..800",omit="zero")
 3: optional string source_instance(length="1..128",omit="zero",pattern="no_control")
 4: optional ChatLaunch launch(omit="absent")
}(unknown_fields="refuse",doc="Untrusted host chat correlation and display only. Empty chat_id opens a send-only source inbox and requires empty title/source_instance. A bound chat uses its independently supplied host ID and current source instance of the same native process. The runtime derives its context from the kept account/program and chat ID. A newer binding retires the former source and receiving instances; no claim grants enrollment or permission.")
struct InboxChange {
 1: required Outcome outcome
 2: required string revision(length="0..128",pattern="no_control")
 3: required string holder(length="0..68",pattern="no_control")
 4: required i64 opened_unix_ms
 5: optional string reason(length="0..256",pattern="no_control",omit="zero")
}(unknown_fields="grant",doc="opened binds one presence context to its actual retained native process. held identifies the registered holder. Same owner/status preserves revision. Handles and context labels grant no authority. reason is set only with forbidden and unavailable: forbidden names why the caller's own process or app is refused (caller:another_account, caller:another_session, caller:no_session_fact, caller:low_integrity, caller:sandboxed, caller:no_program, caller:no_account, caller:no_binding, app:not_turned_on), and unavailable names the fact the runtime could not read this time (unread:binding, unread:process, unread:subject, unread:caller_session, unread:runtime_session). It is one fixed word, never a path, pid, session number or error text, and it grants nothing. A reader that does not know a word acts on the outcome alone.")
struct ChatInboxChange {
 1: required Outcome outcome
 2: required string context(length="0..64",pattern="no_control")
 3: required string revision(length="0..128",pattern="no_control")
 4: required string holder(length="0..68",pattern="no_control")
 5: required i64 opened_unix_ms
 6: optional string reason(length="0..256",pattern="no_control",omit="zero")
}(unknown_fields="grant",doc="Typed native chat open result. Empty chat_id opens only the actual source and returns empty context. For a bound chat the runtime returns its opaque store-scoped canonical receiving context. page allocates the stable address without advertising or replacing any receiver; declare that returned context on the native receiving instance and repeat the same source claim to open it. opened confirms exact native ownership. Labels, titles and returned addresses grant no authority. Legacy source/return routes lacking durable host-chat association remain unadopted and retain exact custody. reason is set only with forbidden and unavailable: forbidden names why the caller's own process or app is refused (caller:another_account, caller:another_session, caller:no_session_fact, caller:low_integrity, caller:sandboxed, caller:no_program, caller:no_account, caller:no_binding, app:not_turned_on), and unavailable names the fact the runtime could not read this time (unread:binding, unread:process, unread:subject, unread:caller_session, unread:runtime_session). It is one fixed word, never a path, pid, session number or error text, and it grants nothing. A reader that does not know a word acts on the outcome alone.")
// One word of the fixed choice-hint vocabulary (last_exchanged, last_typed).
typedef string InboxHint(length="1..32",pattern="ascii_name")
struct Inbox {
 1: required string program(length="1..68",pattern="no_control")
 2: required string context(length="1..64",pattern="no_control")
 3: required string status(length="0..800")
 4: required string revision(length="1..128",pattern="no_control")
 5: required bool watching
 6: required i64 last_seen_unix_ms
 7: optional InboxReach reach(omit="absent")
 8: optional string chat_title(length="0..800",omit="zero")
 // True only on the exact native caller's own row; other/paired rows omit it.
 // Own visibility grants no permission to send to self.
 9: optional bool mine(omit="absent")
 // Shown in conflict/ambiguous_receiver choices only, never acted on.
 // Values come from a fixed vocabulary; readers ignore unknown values.
 10: optional list<InboxHint> hints(length="0..8",omit="zero")
 // When this chat last sent a message to, or received one from, the calling
 // chat, in Unix milliseconds. Absent when they never exchanged one.
 11: optional i64 last_exchanged_unix_ms(omit="zero")
 // Why OA cannot wake this chat now; absent when it can.
 12: optional WakeBlocked wake_blocked(omit="absent")
 // What this chat is doing now; absent when its program states nothing.
 13: optional ChatActivity activity(omit="absent")
}(unknown_fields="grant",doc="program is the registered app resource, not an executable path. status is sanitized untrusted metadata of at most200 Unicode scalar values and800 UTF-8 bytes. reach says how a message reaches this context: open is a live native inbox; queued has no live inbox and messages wait until the session opens it; starts_on_question has no live inbox and a question starts or wakes the session. watching keeps its meaning. reach grants no authority and proves no delivery. hints appear only on conflict/ambiguous_receiver and invalid/chat_required choices: last_exchanged marks the chat that last sent a message to, or received one from, the sending chat; last_typed marks the chat the person last typed in, only when that signal is established. At most one row carries each hint. Hints are shown, never acted on. last_exchanged_unix_ms is when this chat last exchanged a message with the calling chat; it is display data, absent when they never exchanged one, and a send still names its chat.")
struct AgentApplication {
 1: required string program(length="1..68")
 2: required string title(length="0..800")
}(unknown_fields="grant",doc="Registered agent application the kept local caller may ask the person to message. program and sanitized registration title disclose no conversation or permission.")
struct AgentApplications {
 1: required Outcome outcome
 2: required list<AgentApplication> agent_applications(length="0..64")
 3: optional string reason(length="0..64",omit="zero",pattern="no_control")
}(unknown_fields="grant",doc="The agent applications the caller can message now or may ask the person to message, by program and sanitized registration title, in registration order. The caller's own image is left out. Reading it grants nothing.")
struct ProgramChats {
 1: required string program(length="1..68",pattern="no_control")
 2: required i32 chats(range="1..4096")
}(unknown_fields="grant",doc="The number of other reachable chats of one registered program, a count earlier runtimes gave instead of listing them. The current runtime lists every chat and returns no ProgramChats. It names no chat, title or context.")
struct LoopStop {
 1: required string conversation(length="64..64",pattern="no_control")
 2: required string id(length="48..48",pattern="no_control")
 3: required i64 stopped_at_unix_ms
}(unknown_fields="grant",doc="The current stop of one local conversation. The opaque conversation and stop generation select one exact continuation.")
struct LoopPair {
 1: required string id(length="64..64",pattern="no_control")
 2: required string first_application(length="1..68",pattern="no_control")
 3: required string second_application(length="1..68",pattern="no_control")
 4: optional i32 replies(range="0..24",omit="absent")
 5: required list<LoopStop> stops(length="0..1024")
}(unknown_fields="grant",doc="One runtime-observed local program pair. Absent replies inherits the global setting. Zero turns the loop limit off.")
struct LoopPage {
 1: required Outcome outcome
 2: required string revision(length="0..64",pattern="no_control")
 3: required i32 replies(range="0..24")
 4: required list<LoopPair> pairs(length="0..2080")
 5: optional string cursor(length="0..256",pattern="no_control",omit="zero")
}(unknown_fields="grant",chunk="true",doc="One page of at most 256 current stops and at most 960 KiB encoded. A page carries the exact revision and private settings. A pair with stops on two pages repeats its metadata. An empty cursor ends the listing. Other outcomes carry an empty revision, cursor and pairs. Ignore replies on those outcomes.")
struct LoopRepliesEdit {
 1: required string revision(length="64..64",pattern="no_control")
 2: required string pair(length="0..64",pattern="no_control")
 3: optional i32 replies(range="0..24",omit="absent")
}(unknown_fields="refuse",doc="Conditional global or pair edit. An empty pair selects the global value. Absent replies removes a pair override. Values are 0, 6, 12 or 24.")
struct LoopEditResult {
 1: required Outcome outcome
}(unknown_fields="grant",doc="Page means the edit applied. Conflict, invalid, forbidden and unavailable carry no private settings.")
struct InboxPage {
 1: required Outcome outcome
 2: required string cursor(length="0..256",pattern="no_control")
 3: required list<Inbox> inboxes(length="0..64")
 4: optional string reason(length="0..64",omit="zero",pattern="no_control")
 5: optional list<AgentApplication> needs_permission(length="0..64",omit="zero")
 6: optional list<ProgramChats> other_chats(length="0..64",omit="zero")
}(unknown_fields="grant",doc="Permission-filtered stable snapshot pages of at most64 inboxes. The first local page also carries at most64 current enrolled agent applications this kept caller may ask the person to message, with only program and sanitized registration title. Denied, permitted, unenrolled and own-image targets are excluded. Remote and paired listings omit needs_permission. Cursor binds caller, native ownership, rights decisions, roster, needs_permission, semantic row fields and runtime epoch; foreign or changed semantic snapshot is gap. last_seen_unix_ms is observation telemetry excluded from snapshot identity; returned rows carry fresh observed last_seen_unix_ms. Rights outage returns unavailable with no partial page. A local listing returns every chat of the programs the caller may message, by program, title and context, each with last_exchanged_unix_ms when it exchanged a message with the caller. The current runtime leaves other_chats empty on every listing.")
struct Header {
 1: required string message_id(length="1..128",pattern="no_control")
 2: required string from(length="1..68",pattern="no_control")
 3: required string from_context(length="1..64",pattern="no_control")
 4: required string to(length="1..68",pattern="no_control")
 5: required string context(length="1..64",pattern="no_control")
 6: required Kind kind
 7: required string subject(length="0..320")
 8: required string context_id(length="1..128",pattern="no_control")
 9: required i64 expires_unix_ms
 10: optional string reply_to(length="1..128",omit="zero")
 11: optional i64 answer_by_unix_ms(omit="zero")
 12: optional TaskState task_state(omit="absent")
 13: required bool refused
 14: optional MessageRef reference(omit="absent")
 15: optional RemoteOrigin remote_origin(omit="absent")
 16: optional MessageRef reply_reference(omit="absent")
 // Sender outgoing delivery events only. message_id retains the original
 // acceptance; reference is present only for its genuine paired locator.
 // Delivered means the receiver acknowledged its body, never processed it.
 // Failure reports are unconditional; success requires notify_delivered.
 17: optional Delivery delivery(omit="absent")
 18: optional UndeliveredReason undelivered(omit="absent")
 19: optional i64 count(omit="absent",range="1..9223372036854775807")
 // A service's record for this inbox. Kind is note and the body is empty.
 20: optional ServiceEvent event(omit="absent")
}(unknown_fields="grant",doc="delivery, undelivered and count occur only on the sender outgoing delivery events. When the person allows a held send, the sender gets one queued event, without notify_delivered; every other success event needs notify_delivered. That queued event and every undelivered event wake the sender's chat as an incoming note does; their text is OA's own and carries no peer text. delivered proves the receiving inbox acknowledged its body page, never processing. undelivered is terminal non-delivery with a display reason; count is the number of outcomes represented. Local message_id identifies the original acceptance; paired reference qualifies it with the owner peer. Delivery is independent of a question TaskState. Sanitized untrusted assistant-audience metadata. Contains no body or acknowledgment authority. event occurs only on a note OpenAbstractions writes for another service; that note has an empty body and its from is the app whose act it records. Local sender and receiver are registered app resources derived by OA. A remote_origin supplies the authenticated peer separately from unverified origin labels; from is then a claimed application label. reference is the receiving runtime's canonical locator. A foreign reply_reference supplies correlation only.")
struct Message {
 1: required Header header
 2: required string idempotency_key(length="1..128")
 3: required string body(length="0..8192")
}(unknown_fields="grant",doc="Body is untrusted text. Expiry removes body and subject. Persisted opaque delivery cursors acknowledge only a page previously returned to the native owning inbox.")
struct Page {
 1: required Outcome outcome
 2: required string cursor(length="0..256",pattern="no_control")
 3: required string revision(length="0..128",pattern="no_control")
 4: required list<Message> messages(length="0..10")
 5: required list<Header> headers(length="0..50")
 6: optional i64 pending_until_unix_ms(omit="zero",range="0..9223372036854775807")
 7: optional i64 reply_until_unix_ms(omit="zero",range="0..9223372036854775807")
 8: optional string wake(length="0..128",omit="zero",pattern="no_control")
 // Headers only: unread and pending_questions are always present, including zero.
 // Counts are exact for revision over the incoming canonical queue and
 // outgoing delivery event records; coalesced Header.count is a different unit. Notes count.
 // Pending questions are submitted, nonrefused and before both deadlines.
 // Oldest is acceptance in Unix milliseconds, absent when unread is zero.
 // Newest is the newest acceptance among the incoming unread records, absent
 // when none is unread.
 // Body pages omit all four. No body Wait or ACK computes these observations;
 // they assert no wake, delivery, consent or acknowledgement.
 9: optional i64 unread(omit="absent",range="0..9223372036854775807")
 10: optional i64 pending_questions(omit="absent",range="0..9223372036854775807")
 11: optional i64 oldest_unread_unix_ms(omit="absent",range="0..9223372036854775807")
 12: optional i64 newest_unread_unix_ms(omit="absent",range="0..9223372036854775807")
 // Headers only. Exact local replies still eligible for a wake whose
 // original question belongs to this inbox and is within both deadlines.
 // Only the canonical reply of a previously open question contributes.
 13: optional i64 awaited_replies(omit="absent",range="0..50")
 // The oldest key from the same wake-eligible set used by wake.
 14: optional string oldest_wake(length="1..128",omit="zero",pattern="no_control")
}(document="true",unknown_fields="grant",doc="unread counts canonical queued authorized unacknowledged unexpired nonrefused incoming records, notes included, plus unacknowledged outgoing delivery event records for this exact native actor/context. Incoming acceptance remains capped at50; the existing actor event log is capped at1024 records. A coalesced outgoing event counts once in unread; Header.count counts the message outcomes that record represents. Full logs coalesce only the same receiver and delivery state; other pending body-free reports retain canonical custody until a slot is available. This actor cap does not bound retained canonical metadata globally. pending_questions counts only incoming queued submitted questions before both deadlines, as pending_until_unix_ms does. oldest_unread_unix_ms is the oldest acceptance time across both unread sets in Unix milliseconds. Headers always include unread and pending_questions, including zero; oldest_unread_unix_ms is absent when unread is zero. newest_unread_unix_ms is the newest acceptance time among the incoming unread records in Unix milliseconds, absent when there is none. awaited_replies counts wake-eligible local replies linked to this exact original question owner while both question deadlines are active. It is absent on body pages and older runtimes. Body pages omit the summary counts and acceptance times. Summary observation reads no body and acknowledges nothing. body view returns at most10 messages and no headers. headers view returns at most50 pending headers, empty messages and empty cursor; revision is its change predicate. pending_until_unix_ms and reply_until_unix_ms are optional zero-omitted header-only expiry hints computed over all authorized unacknowledged incoming records before projection: submitted nonrefused questions before both deadlines, or nonrefused unexpired replies, for the exact receiving context. Notes and outgoing or terminal events contribute neither hint. Body pages omit both hints. Hints schedule expiry only. wake is the bytewise ordered opaque durable identity of the newest authorized eligible incoming record or unacknowledged outgoing undelivered report for this native actor/context, computed before header projection; delivered reports project none. Empty means no eligible record. oldest_wake is the least key from the same set, absent when empty or unsupported. Hosts persist a binding-scoped submitted high-water mark and submit only a greater current wake, rechecking at submission. ACK or completion may reveal an older wake that never exceeds a prior submitted high-water mark. Body pages omit wake. The token grants no authority, delivery or consent. Lost body replies acknowledge nothing. after acknowledges a received page of this inbox for its current native owner, skipping expired entries; the last 8 acknowledged cursors are no-op positions; an unknown cursor answers gap with the live unacknowledged page and acknowledges nothing.")
service Messages {
 ObserveDeliveryResult ObserveDelivery(1:MessageRef reference,2:string pairing_epoch(length="64..64",pattern="no_control"))(remote="see",readonly="true",doc="Observe body-free delivery evidence for the authenticated original source peer's accepted reference under the actual current pairing epoch. Source runtimes derive the reference from their original native actor's accepted forwarding record before polling. A locator supplies no authority. The receiver checks authenticated source peer, intended local owner and current epoch before and after disclosure. Native direct callers and unrelated peers are forbidden. Revocation or unavailable proof cannot invent a receipt. This method sends no body, grants no resource permission, acknowledges nothing and performs no Send replay.")
 InboxPage InboxesForPerson(1:string cursor(length="0..256",pattern="no_control"))(remote="local",readonly="true",doc="Metadata-only inventory for the actual native Panel operator, under the same personOperator fence as ReadForPerson and StopForPerson. Bound live chat names and runtime last-seen times only; no body, native handle or unbound helper inventory. Cursor binds caller, native ownership, rights, membership, semantic row fields and runtime epoch; foreign or stale semantic cursor is gap. last_seen_unix_ms is observation telemetry excluded from snapshot identity; returned rows carry fresh observed last_seen_unix_ms. Authorization is rechecked before disclosure. Ordinary enrolled helpers and remote callers are forbidden.")
 LoopPage LoopsForPerson(1:optional string cursor(length="0..256",pattern="no_control",omit="absent"))(remote="local",readonly="true",doc="Read the private reply loop setting, permitted local pairs and their current stops under the same native operator fence as InboxesForPerson. Pairs and their stops are bytewise ordered by pair id and conversation. An empty or omitted cursor starts the read. The cursor binds the native operator, runtime epoch, settings revision and last returned position. A rejected cursor answers gap without rows; restart the read.")
 LoopEditResult SetLoopRepliesForPerson(1:LoopRepliesEdit edit)(remote="local",idempotent="false",doc="Change the private default or exact runtime-observed pair override at its current revision. Only the actual native Panel operator in the runtime account can edit.")
 LoopEditResult ContinueLoopForPerson(1:string conversation(length="64..64",pattern="no_control"),2:string stop(length="48..48",pattern="no_control"))(remote="local",idempotent="false",doc="Continue the exact locally stopped conversation when its generation still matches. Only the actual native Panel operator in the runtime account can continue it.")
 ChatInboxChange InboxOpenChat(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:string status(length="0..800"),4:ChatBinding binding,5:optional string predecessor(length="1..256",pattern="no_control",omit="absent"))(remote="local",idempotent="true",doc="Open a send-only source or bind an independently supplied host chat under the retained native owner. source_context identifies the exact actual source row on source_instance, in the caller's native process; it never supplies the receiving address. The runtime allocates and returns that store-scoped address. Until the receiving instance declares the returned context, page preserves existing custody and advertises nothing. A successful newer instance takes over the one inbox and the old source/receiver return ended. A source-only helper is absent from receiving discovery. chat_title is bounded sanitized untrusted display text; absent title is unnamed and last_seen_unix_ms is runtime observation time. Late renewal, invalidation and EOF cannot withdraw a newer owner. predecessor is the host chat ID this chat continues, read by the native adapter from the host's own session record of this chat (a resume, fork or compaction), never from a title, folder or timing. An empty chat_id with a predecessor answers invalid. The runtime honours it only on the chat's first binding, for a predecessor of the same kept account, program and enrollment that no other chat has continued and that holds no open inbox. The chat then receives at the predecessor's address with its waiting messages, and the predecessor's own later binding gets one fresh address.")
 SendResult SendChat(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:ChatSendRequest request)(remote="local",idempotency_key="request.request.idempotency_key",doc="Send under the actual retained source owner while sealing a separate current declared canonical chat return route. Ordinary Send remains unchanged. The immutable acceptance retains the source occurrence and return route separately. Header.from_context and replies use that sealed route. No body ownership, permission or automatic retry is added. A new occurrence cannot reconcile or impersonate the original source occurrence. Remote callers cannot invoke this method.")
 PrepareResult Prepare(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:PrepareRequest request)(remote="local",readonly="true",doc="Current native owning inbox admission and existing filtered discovery select one exact authorized receiver/context. Missing or hidden destinations refuse; ambiguity is conflict/ambiguous_receiver. A send names its chat: a context from a listing or a choice, or a context_title that matches exactly one chat. A receiver alone selects nothing, with one chat or several: it returns invalid/chat_required with the program's known, unretired chats as choices, at most 8, most recently exchanged with the calling chat first, then by latest activity, titles cut to 60 characters, with hints and last_exchanged_unix_ms. With no known chat, return unavailable/no_reachable_chat. An explicit context selects that exact chat, with any supplied context_title checked against it. A title without context may return conflict/ambiguous_receiver with at most 8 choices and titles cut to 60 characters. Service chooses one fresh idempotency key and absolute deadlines under existing question/note bounds. Preparation sends nothing and grants nothing. Natural aliases remain adopter display projection.")
 SendResult Reply(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:string message_id(length="1..128",pattern="no_control"),4:string body(length="0..8192"))(remote="local",idempotent="true",doc="Reply through the existing native recipient/context/Send authority to one canonical incoming question, or to one note addressed to this chat. A note is answered with a note to its sender chat carrying the note as reply_to and its context_id; nothing is pinned. This makes no prior-body-read claim. The service derives route, sanitized subject, original expiry and paired return correlation from stored question/actor facts. Pin the first simplified request fingerprint in the existing question state before dispatch; changed body conflicts and identical calls reconcile existing custody before terminal/deadline rejection. A new occurrence cannot impersonate the original publisher; unreconcilable custody remains unknown. No second store, outbox, permission or automatic retry. Paired return delegates existing permission/epoch/UNKNOWN fences; remote callers cannot invoke or forward this local method.")
 InboxChange InboxOpen(1:string instance(length="1..128",pattern="no_control"),2:string context(length="1..64",pattern="no_control"),3:string status(length="0..800"))(idempotent="true",doc="Open the native caller's live presence context. Current trusted kept-agent class and independent process pin are required. Status has at most200 Unicode scalar values. No launch or activation.")
 InboxPage InboxesList(1:InboxQuery query)(remote="see",readonly="true",doc="Read permission-filtered open inbox metadata with stable bounded pagination. Native local callers may select one paired key. A remote leaf requires empty query.peer_key and filters for its authenticated peer; no presence or message is created.")
 SendResult Send(1:string instance(length="0..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:SendRequest request)(remote="call",idempotency_key="request.idempotency_key",doc="Local admission requires a nonempty retained native owning instance and forbids caller-supplied origin/pairing_epoch. An exact peer_key forwards once after separate source permission; the runtime derives origin claims. Remote admission requires empty instance, intended local peer_key and origin, authorizes only authenticated remote:<SPKI>, and never forwards. Inbox, body and person methods remain local. Exact receiver consent is person-only. Canonical key lookup precedes limits, including remote namespace partitioning. Remote quotas aggregate by peer and receiver. References grant no authority. A remote reply is a new authorized peer Send carrying foreign correlation only; it never mutates a destination-local question. Remote withdrawal is explicitly unsupported before permission or budget effects. Possibly dispatched reply loss is unknown and requires explicit same-peer/key/body reconciliation; no outbox or automatic retry. Current local reply/cancellation rules remain unchanged.")
 Page Wait(1:string instance(length="0..128",pattern="no_control"),2:string context(length="1..64",pattern="no_control"),3:View view,4:string after(length="0..256",pattern="no_control"),5:string revision(length="0..128",pattern="no_control"),6:i64 wait_ms(range="0..30000"))(parked="preflight headers",idempotent="true",doc="body view requires a nonempty actual owning instance, its retained native process and empty revision; after acknowledges only its received page. headers view requires empty instance and after, authenticates the current enrolled native account/program/session for the explicit context, and works without presence or an open inbox. It opens/renews/takes over no inbox and uses revision to wait. An admitted positive-duration headers RPC may establish watching only while its actual native occurrence remains live. Recheck enrollment, exact pair permission and expiry before disclosure. Cancellation ends this wait. Runtime close cancels all waits. No activation, execution or idle-wake claim.")
 Page ReadForPerson(1:string message_id(length="1..128",pattern="no_control"))(readonly="true",doc="Administrative exception for the actual native Panel operator in the runtime account. Returns at most one canonical retained Message, empty cursor and revision; missing or expired returns an empty page. Recheck native operator authority and expiry before disclosure. No acknowledgment, presence, inbox, agent enrollment or gateway tool. Remote receiving never exposes this method. InboxesForPerson and StopForPerson share this operator check. ObserveDelivery serves authenticated source peers. The other methods serve kept agents only.")
 StopResult StopForPerson(1:string message_id(length="1..128",pattern="no_control"))(idempotent="true",doc="Administrative exception for the actual native Panel operator in the runtime account, under the same operator check as ReadForPerson. Stops the receiver start one question woke: the start attempt is durably marked stopped and a running turn is cancelled. It withdraws no permit, acknowledges and changes no message, and starts nothing. Remote receiving never exposes this method.")
 FullToolsResult RequestFullTools(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:FullToolsRequest request)(remote="local",idempotent="true",doc="Kept for integrations built before 0.9.1. It raises the ordinary first-use question for the calling program's permission on the sender chat. The actual retained native owner of this chat names a sender chat whose message reached it. The call reads the calling program's rule application.message_full_tools on app:<sender>/chat/<sender chat>, then on app:<sender>. With ask and no rule it raises or joins the first-use question, with the calling program as its requester, and answers pending with its id. The person's Allow is a Rights rule that lasts until the person turns it off or either app is removed. Remote callers cannot invoke it.")
 TurnWakeResult TurnWake(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:string wake(length="0..128",pattern="no_control"),4:optional WakeBlocked blocked(omit="absent"))(remote="local",idempotent="true",doc="The actual retained native owner of this inbox states which wake started its current turn: a key this runtime projected on this inbox's own headers, or empty when the turn ended or a person's turn began. While set, every message this inbox sends carries the chain of the message that key was projected for. blocked states that the owner's program could not start a turn for wake; the runtime records it for this inbox until a turn starts. It grants, acknowledges and wakes nothing. Remote callers cannot invoke it.")
  TurnWakeResult PersonTurn(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"))(remote="local",idempotent="false",doc="The retained native owner of this inbox reports that the person started the chat's current turn. The runtime holds it until the next TurnWake for this inbox; an answer to another app's action approval from this chat needs it. It also resets the chat's reply-loop count. It grants and wakes nothing. Remote callers cannot invoke it.")
 TurnWakeResult TurnActivity(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:ChatActivity activity)(remote="local",idempotent="true",doc="The actual retained native owner of this inbox states what its chat is doing now, from its program's own events. Senders read the newest statement in SendResult.receiver_activity and Inbox.activity until the inbox closes. It grants, acknowledges and wakes nothing. Remote callers cannot invoke it.")
 StopResult InterruptTurn(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:string message_id(length="1..128",pattern="no_control"))(remote="local",idempotent="true",doc="Ask OA to end the receiving chat's running turn so that it reads this message next. message_id is the id Send, SendChat or Reply returned to this inbox. The message itself is an ordinary one in every case. page means OA asked the receiving chat's program to stop its turn through its own stop; the turn keeps what it wrote. forbidden with reason urgent_not_allowed means the person has not turned on the sending app's application.message_interrupt for the receiving app. conflict means nothing is stopped and the message waits as an ordinary one, with reason not_busy (the chat states no running turn), read (the chat already read it), held (it waits for the person's permission), no_stop (the receiving app declares no stop) or paired_computer (the receiver is on a paired computer). unknown means this inbox sent no such message that OA still holds. A repeated call answers as the first and stops nothing twice.")
 AgentApplications AgentApplicationsList()(remote="local",readonly="true",doc="Read the agent applications the caller can message now or may ask the person to message. The read looks at registrations, enrollments and the caller's message rights only. It opens no conversation and waits for no agent program. page answers the list; unavailable answers while the caller is not admitted or the registrations cannot be read.")
}(wire_name="abstraction.facade/messages@1",doc="Messages between agent chats on this machine and on paired runtimes: a chat sends a note or a question to another app's chat, and OA delivers it, wakes the receiver and carries the reply back. The first calls are InboxOpenChat to bind the caller's chat, Prepare to pick the receiving chat, Send or SendChat to send, Wait to read what arrived, and Reply to answer a question. Use SendChat when InboxOpenChat bound a host chat, so replies reach that chat; use Send when the sending context itself receives the replies. OA derives actors from current account/program/process evidence and never impersonates the person. Durable CAS acceptance, native inbox ownership and person-only pair consent remain receiving authority.")

// Box chats (ruling 2026-12-12 adapters-out-of-runtime 3.5): the runtime's
// generic box launcher serves this for every app whose kept box declares host.
enum BoxChatOutcome {
 1: answered
 2: not_connected
 3: connect_pending
 4: forbidden
 5: unavailable
 6: invalid
}(unknown="refuse",reader="act",doc="answered: the operation succeeded. not_connected: the box's app has no enrolled helper image. connect_pending: the person has not yet answered the app's enrollment. forbidden: the caller is not the proven root of a kept box, or the operation is outside its scope; message says why. unavailable: the helper or the operation could not complete; message says why. invalid: the call's arguments are malformed.")
struct BoxChatCall {
 1: required string chat_id(length="1..128",pattern="no_control")
 2: required string helper(length="1..64",pattern="ascii_name")
 3: required string tool(length="1..64",pattern="ascii_name")
 4: required json arguments(length="2..262144")
}(unknown_fields="refuse",doc="One messages tool call from a chat the box already opened. chat_id is the host program's chat. helper names the helper instance Open started for that chat; a call aimed at a helper that has since ended is refused. It grants nothing. arguments is the tool's JSON object.")
struct BoxChatReply {
 1: required BoxChatOutcome outcome
 2: required json result(length="2..983040")
 3: required string message(length="0..1024",pattern="no_control")
 4: optional string helper(length="1..64",pattern="ascii_name",omit="zero")
}(unknown_fields="grant",doc="An answered Open sets helper, the name of the helper instance it started for the chat. An answered CallTool holds the helper's MCP tool result in result. Other outcomes and operations hold {} and no helper.")
struct BoxChat {
 1: required string chat_id(length="1..128",pattern="no_control")
 2: required string title(length="0..256")
}(unknown_fields="refuse",doc="One host chat in the box's roster, with its untrusted display title.")
enum BoxChatsOutcome {
 1: page
 2: forbidden
 3: unavailable
 4: invalid
 5: exhausted
 6: unknown
}(unknown="refuse",reader="act")
struct BoxChatsResult {
 1: required BoxChatsOutcome outcome
 2: required i64 retained(range="0..512")
 3: required i64 retired(range="0..512")
}(unknown_fields="grant",doc="page reports the box's roster size and the number of chats this call retired. unknown: retirement settlement is pending; the same call may be repeated.")
service BoxChats {
 BoxChatReply Open(1:string chat_id(length="1..128",pattern="no_control"))(remote="local",idempotent="true",doc="Opens the box app's own enrolled helper image for one host chat. The runtime derives the app, box and session from the caller, starts the helper outside the box in its own job with arguments and variables it writes, the chat only as OA_BOX_CHAT_ID, and keeps the chat in the box's roster under application.message_retain. Past the box's cap of live helpers it answers unavailable.")
 BoxChatsResult RetainChats(1:list<BoxChat> chats(length="0..512"),2:bool complete)(remote="local",idempotent="true",doc="Reconciles the box's own roster under application.message_retain. A complete set retires absent chats and settles their queued messages as receiver_gone.")
 BoxChatReply CallTool(1:BoxChatCall call)(remote="local",idempotent="false",doc="Runs one messages tool on the helper Open started for the same box, session and chat. Only the messages tools of abstraction-facade CONTRACT.md, section Agent integrations, cross: oa_messages_inbox_open, oa_messages_inboxes_list, oa_messages_prepare, oa_messages_reply, oa_messages_request_access, oa_messages_request_full_tools, oa_messages_send, oa_messages_wait and oa_messages_watch. Any other tool, and a chat of another box, app or session, answers forbidden. The call ends when the caller ends it.")
 BoxChatReply Close(1:string chat_id(length="1..128",pattern="no_control"))(remote="local",idempotent="true",doc="Ends the chat's helper. A chat with no helper answers answered.")
}(wire_name="abstraction.facade/box-chats@1",doc="The runtime's box chats listener, at the endpoint a box's guest data names as {oa.box_chats.endpoint}. Every call requires the person's account and the proven root process of a kept box whose app's signed declaration names box.host; the proof names that one process by its process identity, because every process in the box can reach the endpoint. The helper is the app's own enrolled image; every call it makes is decided for app:<name>.")
enum WakeOutcome {
 1: accepted
 2: unsupported
 3: not_found
 4: unavailable
 5: invalid
 6: forbidden
}(unknown="refuse",reader="act",doc="accepted: the integration owns starting the turn; it started it, or queued it in the agent program that is already running. unsupported: the agent program cannot run that turn now, with reason no_turn (it has no way to start one), untested (limit_host_tools is true and the integration cannot keep that limit on the installed version of the agent program) or host_tools (the program can never limit its own tools). not_found: reason chat, the agent program no longer has that chat; reason program, the agent program is not installed. unavailable: try again later; reason busy: the agent program is open or runs a turn, and no turn began; reason not_started: the integration could not prepare the turn now, and no turn began; with no reason a turn may have started. invalid: the request is malformed. forbidden: reserved for a transport refusal. After any outcome but accepted the message stays in the chat's mailbox until the chat reads it, and the runtime calls Wake again only for a later message.")
struct WakeRequest {
 1: required string context(length="1..64",pattern="no_control")
 2: required string pointer(length="1..128",pattern="no_control")
 3: required ChatBinding chat
 4: required bool limit_host_tools
}(unknown_fields="refuse",doc="A message waits in a chat that is not reading its mailbox. context is the chat's mailbox, the context InboxOpenChat returned; it decides which chat is meant. pointer is the wake key of that message in that chat, the value TurnWake takes as wake. The integration starts the new turn so that its first messages call is TurnWake with it, which marks the turn as woken, and the turn then reads the message. chat is the chat as the agent program last reported it through InboxOpenChat, or, for a chat first found by its integration's chat listing, as that listing reported it, given so the integration can find and resume that chat; it is data, and no field of it names a program, argument or permission. limit_host_tools true: the turn must run with the agent program's own tools limited to reading and replying until the person allows more through RequestFullTools. An integration that also offers the verb wake_end takes the same request there and answers once the turn its wake started for that context and pointer has ended: applied when the program exited with code 0 and its own result reported success, otherwise unavailable with reason ended:exit, ended:result, ended:killed, or unknown_turn when it started no such turn.")
struct WakeResult {
 1: required WakeOutcome outcome
 2: required string reason(length="0..64",pattern="ascii_lower_token")
}(unknown_fields="grant",doc="reason is one of the words its outcome lists, or empty.")
struct ListedChat {
 1: required ChatBinding chat
 2: required i64 updated_unix_ms(range="1..9223372036854775807")
 3: optional string cwd(length="1..4096",pattern="no_control",local="path",omit="zero")
}(unknown_fields="grant",doc="One chat of the agent program, as its integration lists it. chat is set as the chat's own helper would report it through InboxOpenChat. updated_unix_ms is the last time the program changed the chat. cwd is the chat's working folder as the program records it, used for display and grouping. It starts nothing, and when chat.launch is present it is the same folder.")
struct ChatsRequest {
 1: optional string cursor(length="0..512",pattern="no_control",omit="zero")
}(unknown_fields="refuse",doc="Asks an agent integration's instance for its program's chats, newest first. An empty cursor starts at the newest chat, and any other cursor is the one the previous ChatsResult returned.")
struct ChatsResult {
 1: required list<ListedChat> chats(length="0..1024")
 2: required string cursor(length="0..512",pattern="no_control")
}(unknown_fields="grant",doc="One page of chats, newest first. An empty cursor means the listing is complete. The page holds as many chats as fit in one instance frame. The total has no limit.")
