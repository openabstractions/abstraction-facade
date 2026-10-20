#ifndef ABSTRACTION_FACADE_APPMODEL_H
#define ABSTRACTION_FACADE_APPMODEL_H

#include <stddef.h>
#include <stdint.h>

#if defined(_WIN32) && defined(OA_APPMODEL_SHARED)
# if defined(OA_APPMODEL_BUILD)
#  define OA_APPMODEL_API __declspec(dllexport)
# else
#  define OA_APPMODEL_API __declspec(dllimport)
# endif
#else
# define OA_APPMODEL_API
#endif

#ifdef __cplusplus
extern "C" {
#endif

/* Application-local state. These handles confer no OA identity or authority.
 * Every input span is borrowed for the duration of the call and copied when
 * retained. Every output is copied into caller-owned memory. No foreign
 * callback executes inside a library call or while the state mutex is held. */
typedef struct oa_appmodel oa_appmodel;
typedef struct oa_appmodel_session oa_appmodel_session;
typedef uint64_t oa_appmodel_context;
typedef uint64_t oa_appmodel_call;
typedef struct { const char *data; size_t size; } oa_appmodel_bytes;
typedef struct { char *data; size_t capacity; size_t size; } oa_appmodel_buffer;
typedef struct { const char *word; size_t offset; } oa_appmodel_error;
typedef enum {
    OA_APPMODEL_OK = 0, OA_APPMODEL_EMPTY = 1, OA_APPMODEL_BUFFER = 2,
    OA_APPMODEL_INVALID = 3, OA_APPMODEL_CLOSED = 4, OA_APPMODEL_INTERNAL = 5,
    OA_APPMODEL_NOT_FOUND = 6, OA_APPMODEL_BUSY = 7
} oa_appmodel_status;
typedef enum {
    OA_APPMODEL_REPLY = 1, OA_APPMODEL_COMMAND = 2,
    OA_APPMODEL_REVEAL = 3, OA_APPMODEL_UNDO = 4,
    OA_APPMODEL_UPDATED = 5, OA_APPMODEL_CONTEXTS = 6,
    OA_APPMODEL_TOOLS = 7, OA_APPMODEL_RELEASE = 8,
    OA_APPMODEL_ACTIVATE = 9, OA_APPMODEL_PROPOSALS = 10, OA_APPMODEL_READ = 11,
    OA_APPMODEL_CONTEXT_RETIRED = 12, OA_APPMODEL_FAULT = 13 /* terminal scalar, empty body */
} oa_appmodel_event_kind;
typedef struct {
    oa_appmodel_event_kind kind;
    oa_appmodel_context context;
    oa_appmodel_call call;
    uint64_t request;
    uint64_t callback;
} oa_appmodel_event;

/* Each projection is two JSON arrays of existing generated Entity/Collection
 * records. Properties retain their original JSON spans. The core validates
 * the whole projection before publishing a step and removes hidden fields. */
typedef struct {
    oa_appmodel_bytes entities;
    oa_appmodel_bytes collections;
} oa_appmodel_projection;

/* Callback completion carries a summary for propose, opaque object effects
 * for apply, or one of FAC-M11's five refusal words and a reason. undo is an
 * application-owned reference, returned later in an UNDO/RELEASE event.
 * Supplying the current projection performs the handler's final commit even
 * after a refusal. Separate person commits pass call=0 to commit().
 * ABI3: a refusal whose reason is app:<word> may also be unknown, and detail
 * carries the application's one sentence beside it (FAC-M11). */
typedef struct {
    oa_appmodel_bytes outcome;
    oa_appmodel_bytes reason;
    oa_appmodel_bytes summary;
    oa_appmodel_bytes effects;
    uint64_t undo;
    uint64_t job;
    oa_appmodel_projection projection;
    oa_appmodel_bytes detail;
} oa_appmodel_completion;

OA_APPMODEL_API uint32_t oa_appmodel_abi_version(void);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_default_bounds(oa_appmodel_buffer *);
/* Correlation IDs allocated by the same instance avoid collisions between
 * native sessions and direct binding requests using one host event pump. */
OA_APPMODEL_API uint64_t oa_appmodel_request_id(oa_appmodel *);
/* Admitted requests plus app-held unfinished job reporting handles. */
OA_APPMODEL_API uint64_t oa_appmodel_pending(oa_appmodel *);
/* bounds is one generated ContextBounds record; extensions is a JSON string
 * array. Neither function consults a runtime, registry or environment. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_create(
    oa_appmodel_bytes instance, oa_appmodel_bytes bounds,
    oa_appmodel_bytes extensions, oa_appmodel **out, oa_appmodel_error *error);
/* The binding serializes destruction against all native entry calls and owns
 * the instance until all issued callbacks/waits retire. BUSY leaves it alive.
 * Callback/job references owned by the application keep their binding alive;
 * closing mediation does not release their storage or imply cancellation. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_destroy(oa_appmodel *model);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_kind(
    oa_appmodel *, oa_appmodel_bytes generated_kind, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_command(
    oa_appmodel *, oa_appmodel_bytes generated_spec, uint64_t callback, oa_appmodel_error *);
/* Side-effect-free constructor prefix; full registration rechecks it. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_declaration_prefix(
    oa_appmodel*, oa_appmodel_bytes name, oa_appmodel_bytes class_word, oa_appmodel_error*);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_withdraw_kind(oa_appmodel *, oa_appmodel_bytes name, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_withdraw_command(oa_appmodel *, oa_appmodel_bytes name, oa_appmodel_error *);
/* ABI2: activation declarations belong to their MCP carrier. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_session_activation(
    oa_appmodel_session*, oa_appmodel_bytes application, oa_appmodel_bytes generated_verb,
    uint64_t callback, oa_appmodel_error*);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_session_tool_kind(
    oa_appmodel_session*, oa_appmodel_bytes name, oa_appmodel_buffer*);
/* An actual issued host callback failed. One terminal internal fault; no JSON input. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_callback_fault(oa_appmodel*, oa_appmodel_call, oa_appmodel_error*);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_context_open(
    oa_appmodel *, oa_appmodel_bytes name, oa_appmodel_bytes title,
    oa_appmodel_projection, oa_appmodel_context *, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_context_ref(
    oa_appmodel *, oa_appmodel_context, oa_appmodel_buffer *, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_context_entry(
    oa_appmodel *, oa_appmodel_context, oa_appmodel_buffer *, oa_appmodel_error *);
/* Proposal presentation uses existing generated records and caller buffers.
 * Rows are oldest first; EMPTY means there is no row at this index. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_proposal_at(
    oa_appmodel *, oa_appmodel_context, size_t index, oa_appmodel_buffer *command,
    oa_appmodel_buffer *generated_invocation, oa_appmodel_buffer *generated_result, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_apply_proposal(
    oa_appmodel *, oa_appmodel_context, uint64_t request, oa_appmodel_bytes proposal, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_commit(
    oa_appmodel *, oa_appmodel_context, oa_appmodel_call,
    oa_appmodel_projection, oa_appmodel_error *);
/* BUFFER/invalid leaves the context unchanged. A successful call returns the
 * exact patch, or an empty buffer for no step; retries revalidate current state. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_commit_patch(
    oa_appmodel*, oa_appmodel_context, oa_appmodel_call, oa_appmodel_projection, oa_appmodel_buffer*, oa_appmodel_error*);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_replace(
    oa_appmodel *, oa_appmodel_context, oa_appmodel_projection, oa_appmodel_error *);
/* Replace the app-owned selection views atomically using generated Selection[]. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_set_selections(
    oa_appmodel*, oa_appmodel_context, oa_appmodel_call, oa_appmodel_bytes, oa_appmodel_error*);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_select(
    oa_appmodel *, oa_appmodel_context, oa_appmodel_bytes generated_selection, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_context_close(
    oa_appmodel *, oa_appmodel_context, oa_appmodel_error *);
/* ABI3: close with the application's cause, one ApplicationCause record
 * (reason app:<word>, optional detail). For the rest of the context's epoch a
 * call naming it reads unavailable with that reason and detail; the core keeps
 * the 64 latest such contexts, and an older one reads not_found/context. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_context_close_cause(
    oa_appmodel *, oa_appmodel_context, oa_appmodel_bytes cause, oa_appmodel_error *);
/* ABI3: *by_person is 1 when the gateway marked this command call as the
 * person's (tools/call _meta org.openabstractions/appmodel by_person), else 0. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_call_by_person(
    oa_appmodel *, oa_appmodel_call, int *by_person, oa_appmodel_error *);
/* Release the caller's closed-context handle. Issued calls and accepted jobs
 * retain their own context lifetime; a released handle is no longer queried. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_context_release(
    oa_appmodel *, oa_appmodel_context, oa_appmodel_error *);
/* method is an existing appmodel tool name, record is its generated request.
 * request is caller correlation only. At most 1024 unconsumed requests are
 * admitted per instance; BUSY admits no new request. Replies and callbacks are
 * pulled through next(). A BUFFER result leaves the event queued and reports
 * the required size. Each accepted request produces exactly one REPLY. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_submit(
    oa_appmodel *, uint64_t request, oa_appmodel_bytes method,
    oa_appmodel_bytes record, oa_appmodel_error *);
/* Reentrant submission by the callback currently holding this context's
 * serial admission. Other callers remain queued. The parent handle is never
 * inferred from a thread ID or caller-provided JSON member. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_submit_from_call(
    oa_appmodel *, oa_appmodel_call parent, uint64_t request,
    oa_appmodel_bytes method, oa_appmodel_bytes record, oa_appmodel_error *);
/* Atomically resolves the current context ref and takes its first read page.
 * A missing context/entity returns its generated not_found snapshot; MCP owns
 * generation-specific Resource not found projection. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_resource(
    oa_appmodel *, uint64_t request, oa_appmodel_bytes context,
    oa_appmodel_bytes entity, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_next(
    oa_appmodel *, oa_appmodel_event *, oa_appmodel_buffer *, oa_appmodel_error *);
/* ABI3: a waitable OS handle, signalled while next() has work: an event is
 * queued, or an app_changes wait is due. Windows: a manual-reset event HANDLE.
 * POSIX: a file descriptor that polls readable. The model owns it until
 * destroy; the caller only waits on it and never closes, sets or reads it.
 * The signal is level-triggered: a host drains next() until EMPTY, then waits. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_wait_handle(oa_appmodel *, uint64_t *handle);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_complete(
    oa_appmodel *, oa_appmodel_call, const oa_appmodel_completion *, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_complete_activation(
    oa_appmodel *, oa_appmodel_call, oa_appmodel_bytes generated_result, oa_appmodel_error *);
/* Read-time application data supplies ephemeral fields only. Ordinary and
 * derived properties remain the committed projection; this creates no step. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_complete_read(
    oa_appmodel *, oa_appmodel_call, oa_appmodel_projection, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_refuse_read(
    oa_appmodel *, oa_appmodel_call, oa_appmodel_bytes generated_snapshot_refusal, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_job_start(
    oa_appmodel *, oa_appmodel_context, uint64_t *job, oa_appmodel_buffer *generated_id,
    oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_job_finish(
    oa_appmodel *, uint64_t job, oa_appmodel_bytes effects, oa_appmodel_bytes failure_reason,
    oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_job_release(oa_appmodel *, uint64_t job, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_end_proposal(
    oa_appmodel *, oa_appmodel_context, oa_appmodel_bytes proposal, oa_appmodel_error *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_end_undo_group(
    oa_appmodel *, oa_appmodel_context, oa_appmodel_bytes group, oa_appmodel_error *);
/* Retire mediation. Already issued callbacks remain completable; their
 * application-owned work is never cancelled or rolled back by this operation. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_close(oa_appmodel *, oa_appmodel_error *);

/* The same MCP session from a foreign-language scheduler. It borrows and
 * retains model storage. The host owns the sole model event pump and forwards
 * events after next() returns; callback events remain host-owned. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_session_create(
    oa_appmodel *, oa_appmodel_bytes name, oa_appmodel_bytes version, oa_appmodel_session **);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_session_receive(
    oa_appmodel_session *, uint64_t ticket, oa_appmodel_bytes frame, int *responding);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_session_accept(
    oa_appmodel_session *, const oa_appmodel_event *, oa_appmodel_bytes canonical,
    int *consumed, uint64_t *host_ticket);
/* OK with size0 and ticket!=0 is an actual terminal host completion suppressed
 * on the MCP wire. EMPTY means no output/completion is currently available. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_session_next(oa_appmodel_session *, uint64_t *ticket, oa_appmodel_buffer *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_session_retire(oa_appmodel_session *);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_session_destroy(oa_appmodel_session *);
/* Scalar/pointer-only projections for hosts whose FFI cannot pass C structs
 * by value. Span pointers are nonnull and borrowed only for this call. */
OA_APPMODEL_API oa_appmodel_status oa_appmodel_create_p(const oa_appmodel_bytes*, const oa_appmodel_bytes*, const oa_appmodel_bytes*, oa_appmodel**, oa_appmodel_error*);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_session_activation_p(oa_appmodel_session*, const oa_appmodel_bytes*, const oa_appmodel_bytes*, uint64_t, oa_appmodel_error*);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_complete_activation_p(oa_appmodel*, uint64_t, const oa_appmodel_bytes*, oa_appmodel_error*);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_session_create_p(oa_appmodel*, const oa_appmodel_bytes*, const oa_appmodel_bytes*, oa_appmodel_session**);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_session_receive_p(oa_appmodel_session*, uint64_t, const oa_appmodel_bytes*, int*);
OA_APPMODEL_API oa_appmodel_status oa_appmodel_session_accept_p(oa_appmodel_session*, const oa_appmodel_event*, const oa_appmodel_bytes*, int*, uint64_t*);

#ifdef __cplusplus
}
#endif
#endif
