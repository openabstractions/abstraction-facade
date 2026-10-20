namespace * abstraction.facade.messages
include "../abstraction-rights/rights.thrift"

// Private development profile. No published Messages baseline exists.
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
struct MessageRef {
 1: required string owner_peer_key(length="64..64",pattern="no_control")
 2: required string message_id(length="1..128",pattern="no_control")
}(unknown_fields="refuse",doc="A peer-qualified canonical locator. It supplies no permission, body access or terminal authority.")
struct InboxQuery {
 1: required string cursor(length="0..256",pattern="no_control")
 2: optional string peer_key(length="64..64",omit="zero",pattern="no_control")
 3: optional string pairing_epoch(length="64..64",omit="zero",pattern="no_control")
 4: optional string receiver(length="1..68",omit="zero",pattern="no_control")
}(unknown_fields="refuse",doc="Local listing omits peer_key, receiver and pairing_epoch. Paired listing requires one exact active peer_key and exact app:<receiver>; both runtimes quietly authorize that target before pagination. Other receivers cannot affect its rows or cursor. Local callers omit pairing_epoch; the source supplies its frozen pairing transcript, which must match the remote leaf's current epoch. Cursor binds native observer, peer, epoch and receiver.")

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
}(unknown_fields="grant",doc="page means the receiver start this question woke is stopped: its attempt is marked stopped and a running turn is cancelled. conflict means no start of this question is pending or running. Stopping withdraws no permit and changes no message.")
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
}(unknown_fields="grant",doc="question is the open Asks question's id, set with pending, which the agent tells the person (decisions/RULING-2026-11-28-s5-promotion.md). allowed means the person allowed this sender's messages full use of the caller's tools in this one thread until until_unix_ms. pending means the person's question is open. not_allowed means no answer allows it: never asked, Not now, expired or closed. forbidden means the caller does not own the chat or the two chats share no thread. The answer grants no Messages, Rights or other permission.")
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
}(unknown_fields="grant",doc="opened binds one presence context to its actual retained native process. held identifies the registered holder. Same owner/status preserves revision. Handles and context labels grant no authority.")
struct ChatInboxChange {
 1: required Outcome outcome
 2: required string context(length="0..64",pattern="no_control")
 3: required string revision(length="0..128",pattern="no_control")
 4: required string holder(length="0..68",pattern="no_control")
 5: required i64 opened_unix_ms
}(unknown_fields="grant",doc="Typed native chat open result. Empty chat_id opens only the actual source and returns empty context. For a bound chat the runtime returns its opaque store-scoped canonical receiving context. page allocates the stable address without advertising or replacing any receiver; declare that returned context on the native receiving instance and repeat the same source claim to open it. opened confirms exact native ownership. Labels, titles and returned addresses grant no authority. Legacy source/return routes lacking durable host-chat association remain unadopted and retain exact custody.")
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
}(unknown_fields="grant",doc="program is the registered app resource, not an executable path. status is sanitized untrusted metadata of at most200 Unicode scalar values and800 UTF-8 bytes. reach says how a message reaches this context: open is a live native inbox; queued has no live inbox and messages wait until the session opens it; starts_on_question has no live inbox and a question starts or wakes the session. watching keeps its meaning. reach grants no authority and proves no delivery. hints appear only on conflict/ambiguous_receiver choices: last_exchanged marks the chat that last sent a message to, or received one from, the sending chat; last_typed marks the chat the person last typed in, only when that signal is established. At most one row carries each hint. Hints are shown, never acted on.")
struct AgentApplication {
 1: required string program(length="1..68")
 2: required string title(length="0..800")
}(unknown_fields="grant",doc="Registered agent application the kept local caller may ask the person to message. program and sanitized registration title disclose no conversation or permission.")
struct ProgramChats {
 1: required string program(length="1..68",pattern="no_control")
 2: required i32 chats(range="1..4096")
}(unknown_fields="grant",doc="The number of other reachable chats of one registered program that a local listing counts instead of listing. It names no chat, title or context.")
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
}(unknown_fields="grant",doc="Permission-filtered stable snapshot pages of at most64 inboxes. The first local page also carries at most64 current enrolled agent applications this kept caller may ask the person to message, with only program and sanitized registration title. Denied, permitted, unenrolled and own-image targets are excluded. Remote and paired listings omit needs_permission. Cursor binds caller, native ownership, rights decisions, roster, needs_permission, semantic row fields and runtime epoch; foreign or changed semantic snapshot is gap. last_seen_unix_ms is observation telemetry excluded from snapshot identity; returned rows carry fresh observed last_seen_unix_ms. Rights outage returns unavailable with no partial page. A local listing returns the caller's own rows and the chats the caller has a thread with; every other reachable chat is counted per program in other_chats on the first page, with no title or context.")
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
}(unknown_fields="grant",doc="delivery, undelivered and count occur only on the sender outgoing delivery events. delivered proves the receiving inbox acknowledged its body page, never processing. undelivered is terminal non-delivery with a display reason; count is the number of outcomes represented. Local message_id identifies the original acceptance; paired reference qualifies it with the owner peer. Delivery is independent of a question TaskState. Sanitized untrusted assistant-audience metadata. Contains no body or acknowledgment authority. Local sender and receiver are registered app resources derived by OA. A remote_origin supplies the authenticated peer separately from unverified origin labels; from is then a claimed application label. reference is the receiving runtime's canonical locator. A foreign reply_reference supplies correlation only.")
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
 SendResult SendChat(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:ChatSendRequest request)(remote="local",idempotency_key="request.request.idempotency_key",doc="Send under the actual retained source owner while sealing a separate current declared canonical chat return route. Ordinary Send remains unchanged. The immutable acceptance retains the source occurrence and return route separately. Header.from_context and replies use that sealed route. No body ownership, permission or automatic retry is added. A new occurrence cannot reconcile or impersonate the original source occurrence. Remote callers cannot invoke this operation.")
 PrepareResult Prepare(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:PrepareRequest request)(remote="local",readonly="true",doc="Current native owning inbox admission and existing filtered discovery select one exact authorized receiver/context. Missing or hidden destinations refuse; ambiguity is conflict/ambiguous_receiver. Without context or context_title, exactly one live inbox of the authorized local program is selected; two or more return conflict/ambiguous_receiver with those live chats as choices, at most 8, most recently opened first, titles cut to 60 characters, with hints, and nothing selected. With no live inbox, return unavailable/no_reachable_chat. An explicit context selects that exact chat, with any supplied context_title checked against it. A title without context may return conflict/ambiguous_receiver with at most 8 choices and titles cut to 60 characters. Service chooses one fresh idempotency key and absolute deadlines under existing question/note bounds. Preparation sends nothing and grants nothing. Natural aliases remain adopter display projection.")
 SendResult Reply(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:string message_id(length="1..128",pattern="no_control"),4:string body(length="0..8192"))(remote="local",idempotent="true",doc="Reply through the existing native recipient/context/Send authority to one canonical incoming question, or to one note addressed to this chat. A note is answered with a note to its sender chat carrying the note as reply_to and its context_id; nothing is pinned. This makes no prior-body-read claim. The service derives route, sanitized subject, original expiry and paired return correlation from stored question/actor facts. Pin the first simplified request fingerprint in the existing question state before dispatch; changed body conflicts and identical calls reconcile existing custody before terminal/deadline rejection. A new occurrence cannot impersonate the original publisher; unreconcilable custody remains unknown. No second store, outbox, permission or automatic retry. Paired return delegates existing permission/epoch/UNKNOWN fences; remote callers cannot invoke or forward this local operation.")
 InboxChange InboxOpen(1:string instance(length="1..128",pattern="no_control"),2:string context(length="1..64",pattern="no_control"),3:string status(length="0..800"))(idempotent="true",doc="Open the native caller's live presence context. Current trusted kept-agent class and independent process pin are required. Status has at most200 Unicode scalar values. No launch or activation.")
 InboxPage InboxesList(1:InboxQuery query)(remote="see",readonly="true",doc="Read permission-filtered open inbox metadata with stable bounded pagination. Native local callers may select one paired key. A remote leaf requires empty query.peer_key and filters for its authenticated peer; no presence or message is created.")
 SendResult Send(1:string instance(length="0..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:SendRequest request)(remote="call",idempotency_key="request.idempotency_key",doc="Local admission requires a nonempty retained native owning instance and forbids caller-supplied origin/pairing_epoch. An exact peer_key forwards once after separate source permission; the runtime derives origin claims. Remote admission requires empty instance, intended local peer_key and origin, authorizes only authenticated remote:<SPKI>, and never forwards. Inbox/body/person operations remain local. Exact receiver consent is person-only. Canonical key lookup precedes limits, including remote namespace partitioning. Remote quotas aggregate by peer and receiver. References grant no authority. A remote reply is a new authorized peer Send carrying foreign correlation only; it never mutates a destination-local question. Remote withdrawal is explicitly unsupported before permission or budget effects. Possibly dispatched reply loss is unknown and requires explicit same-peer/key/body reconciliation; no outbox or automatic retry. Current local reply/cancellation rules remain unchanged.")
 Page Wait(1:string instance(length="0..128",pattern="no_control"),2:string context(length="1..64",pattern="no_control"),3:View view,4:string after(length="0..256",pattern="no_control"),5:string revision(length="0..128",pattern="no_control"),6:i64 wait_ms(range="0..30000"))(idempotent="true",doc="body view requires a nonempty actual owning instance, its retained native process and empty revision; after acknowledges only its received page. headers view requires empty instance and after, authenticates the current enrolled native account/program/session for the explicit context, and works without presence or an open inbox. It opens/renews/takes over no inbox and uses revision to wait. An admitted positive-duration headers RPC may establish watching only while its actual native occurrence remains live. Recheck enrollment, exact pair permission and expiry before disclosure. Cancellation ends this wait. Runtime close cancels all waits. No activation, execution or idle-wake claim.")
 Page ReadForPerson(1:string message_id(length="1..128",pattern="no_control"))(readonly="true",doc="Administrative exception for the actual native Panel operator in the runtime account. Returns at most one canonical retained Message, empty cursor and revision; missing or expired returns an empty page. Recheck native operator authority and expiry before disclosure. No acknowledgment, presence, inbox, agent enrollment or gateway tool. Remote receiving never exposes this method. InboxesForPerson and StopForPerson share this operator check. ObserveDelivery serves authenticated source peers. The other methods remain kept-agent operations.")
 StopResult StopForPerson(1:string message_id(length="1..128",pattern="no_control"))(idempotent="true",doc="Administrative exception for the actual native Panel operator in the runtime account, under the same operator check as ReadForPerson. Stops the receiver start one question woke: the start attempt is durably marked stopped and a running turn is cancelled. It withdraws no permit, acknowledges and changes no message, and starts nothing. Remote receiving never exposes this method.")
 FullToolsResult RequestFullTools(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:FullToolsRequest request)(remote="local",idempotent="true",doc="S5 promotion (decisions/RULING-2026-11-22-S5-reply-only.md): the actual retained native owner of this chat asks whether the person allowed one sender's messages to use all of its tools in one thread, and with ask raises the runtime's person-only question. The runtime asks as itself; no answerer, responder or agent answers it, and only the person's Allow through the Panel or its popup counts. The answer is kept in the runtime's memory per account, receiving program and chat, sender and sender chat. It ends at the first of 24 hours after the answer, either chat's inbox closing, and a runtime restart. One question is open per receiving program; a second request answers pending with its id. After Not now or an unanswered close, the receiving chat asks again only after 10 minutes. Remote callers cannot invoke it.")
 TurnWakeResult TurnWake(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"),3:string wake(length="0..128",pattern="no_control"))(remote="local",idempotent="true",doc="The actual retained native owner of this inbox states which wake started its current turn: a key this runtime projected on this inbox's own headers, or empty when the turn ended or a person's turn began. While set, every message this inbox sends carries the chain of the message that key was projected for. It grants, acknowledges and wakes nothing. Remote callers cannot invoke it.")
  TurnWakeResult PersonTurn(1:string instance(length="1..128",pattern="no_control"),2:string source_context(length="1..64",pattern="no_control"))(remote="local",idempotent="false",doc="The actual retained native owner of this inbox records a person turn for its exact chat, resetting its reply-loop count. The keyed Claude host adapter submits it after an empty TurnWake for an admitted composer prompt. It grants, reads and wakes nothing. Remote callers cannot invoke it.")
}(wire_name="abstraction.facade/messages@1",doc="PRIVATE DEVELOPMENT kept-agent communication at the existing native applications host. Codex sender and Claude receiver use separate explicitly kept native launchers. OA derives actors from current account/program/process evidence and never impersonates the person. Durable CAS acceptance, native inbox ownership and person-only pair consent remain receiving authority. Active Wait is the first milestone; reliable idle delivery/rearm and public API freeze remain held.")
