#pragma once
#include <abstraction/facade/jobs.hpp>
#include <set>

namespace abstraction::facade {
namespace job_detail {
inline void validate_inventory(const job_api::InventoryPage& page, const std::string& cursor, std::int64_t limit) {
    if (page.outcome != "page") {
        if (!resolution_detail::contains({"gap", "forbidden", "invalid", "unavailable"}, std::string(wire_name(page.outcome))) ||
            !page.snapshots.empty() || !page.next.empty() || page.complete)
            throw job_api::ServiceError("invalid_inventory", "inconsistent refusal page");
        return;
    }
    if (limit < 1 || limit > 64 || page.snapshots.size() > static_cast<std::size_t>(limit) || page.next.size() > 128 || !job_api::detail::valid_utf8(page.next) ||
        (page.complete ? !page.next.empty() : (page.next.empty() || page.next == cursor)))
        throw job_api::ServiceError("invalid_inventory", "invalid page bounds or cursor progress");
    std::set<std::string> operations;
    std::string owner;
    for (const auto& s : page.snapshots) {
        validate_snapshot(s);
        if (!owner.empty() && owner != s.receipt.logical_owner)
            throw job_api::ServiceError("invalid_inventory", "mixed logical owners");
        owner = s.receipt.logical_owner;
        const auto& r = s.receipt;
        if (r.identity.key.empty() || r.identity.history_epoch.empty() || r.logical_owner.empty() ||
            r.operation_id.empty() || r.history_retention_ms <= 0 ||
            !resolution_detail::distinct(r.accepted_guarantees) || !operations.insert(r.operation_id).second)
            throw job_api::ServiceError("invalid_inventory", "invalid or duplicate receipt");
    }
}
inline void observe_bounds(const std::string& after, std::int64_t wait_ms) {
    if (after.size() > 256 || !job_api::detail::valid_utf8(after) || wait_ms < 0 || wait_ms > JobsClient::kMaxFollowWaitMs)
        throw job_api::ServiceError("invalid_observation", "invalid inventory observation bounds");
}
// inventory_observation holds one answer to its outcome's cursor rule
// (JOB-N4). An earlier provider's unknown_method throws ServiceError code
// unsupported.
template <class Call>
job_api::InventoryObservation inventory_observation(Call call, const std::string& after) {
    job_api::InventoryObservation result;
    try {
        result = call();
    } catch (const job_api::ServiceError& error) {
        if (error.code != "unknown_method") throw;
        throw job_api::ServiceError("unsupported", "the provider predates inventory observation");
    }
    bool consistent;
    switch (result.outcome) {
    case job_api::InventoryObservationOutcome::Changed:
        consistent = !result.next.empty() && result.next != after;
        break;
    case job_api::InventoryObservationOutcome::Unchanged:
    case job_api::InventoryObservationOutcome::Gap:
        consistent = !after.empty() && result.next == after;
        break;
    default:
        consistent = result.next.empty();
        break;
    }
    if (!consistent || result.next.size() > 256 || wire_name(result.outcome).empty())
        throw job_api::ServiceError("invalid_observation", "inconsistent inventory observation");
    return result;
}
}
// Read-only binding. Cursors belong to this service and caller scope. A lost
// initial reply starts a new enumeration; this client never retries implicitly.
class JobInventoryClient : public job_api::JobInventory {
public:
    explicit JobInventoryClient(std::string endpoint, std::uint32_t timeout_ms = ipc::kNoCallLimit)
        : endpoint_(std::move(endpoint)), transport_(endpoint_, timeout_ms, JobsClient::kMaxFrameBytes), timeout_ms_(timeout_ms), owner_(std::make_shared<Owner>()) {}
    JobInventoryClient(std::string endpoint, ipc::Deadline deadline)
        : endpoint_(std::move(endpoint)), transport_(endpoint_, deadline, JobsClient::kMaxFrameBytes), deadline_(deadline), owner_(std::make_shared<Owner>()) {}
    JobInventoryClient with_deadline(ipc::Deadline deadline) const {
        auto copy = *this;
        copy.transport_ = ipc::FrameTransport(endpoint_, deadline, JobsClient::kMaxFrameBytes).with_cancellation(cancellation_).with_server_expectation(server_);
        copy.deadline_ = deadline;
        return copy;
    }
    JobInventoryClient with_server_expectation(std::optional<ipc::ServerExpectation> server) const {auto copy=*this;copy.server_=std::move(server);copy.transport_=transport_.with_server_expectation(copy.server_);return copy;}
 JobInventoryClient with_cancellation(ipc::CancellationToken token) const {
        auto copy = *this;
        copy.cancellation_ = std::move(token);
        copy.transport_ = transport_.with_cancellation(copy.cancellation_);
        return copy;
    }
    job_api::InventoryPage list_work(const std::string& cursor, const std::int64_t& limit) override {
        if (limit < 1 || limit > 64 || cursor.size() > 128 || !job_api::detail::valid_utf8(cursor))
            throw job_api::ServiceError("invalid_request", "inventory limit must be 1..64");
        job_api::JobInventoryClient<ipc::FrameTransport> client(transport_);
        auto page = client.list_work(cursor, limit);
        job_detail::validate_inventory(page, cursor, limit);
        if (!page.snapshots.empty()) {
            std::lock_guard<std::mutex> lock(owner_->mutex);
            const auto& owner = page.snapshots.front().receipt.logical_owner;
            if (!owner_->value.empty() && owner_->value != owner)
                throw job_api::ServiceError("invalid_inventory", "logical owner changed");
            owner_->value = owner;
        }
        return page;
    }
    // One bounded wait for a change list_work would answer differently for
    // this caller (JOB-N4). As a follow, its exchange gets the call budget
    // plus wait_ms; a caller's absolute deadline still caps it. On changed
    // the caller lists again; on gap it restarts with an empty after. An
    // earlier provider throws ServiceError code unsupported.
    job_api::InventoryObservation observe_inventory(const std::string& after, const std::int64_t& wait_ms) override {
        job_detail::observe_bounds(after, wait_ms);
        auto transport = ipc::FrameTransport(endpoint_, timeout_ms_ == ipc::kNoCallLimit ? ipc::kNoCallLimit : timeout_ms_ + static_cast<std::uint32_t>(wait_ms), JobsClient::kMaxFrameBytes)
                             .with_cancellation(cancellation_).with_server_expectation(server_);
        if (deadline_) transport = transport.with_call_deadline(*deadline_);
        job_api::JobInventoryClient<ipc::FrameTransport> client(transport);
        return job_detail::inventory_observation([&] { return client.observe_inventory(after, wait_ms); }, after);
    }
private:
    std::string endpoint_;
    ipc::CancellationToken cancellation_;
 std::optional<ipc::ServerExpectation> server_;
    ipc::FrameTransport transport_;
    std::uint32_t timeout_ms_ = ipc::kNoCallLimit;
    std::optional<ipc::Deadline> deadline_;
    struct Owner { std::mutex mutex; std::string value; };
    std::shared_ptr<Owner> owner_;
};

// One bounded wait for a change ListAccountWork or ListAccountUnits would
// answer differently (JOB-N4), through resolve_job_operator's client, whose
// transport carries the call budget plus the longest wait. On changed the
// caller lists again; on gap it restarts with an empty after. An earlier
// provider throws ServiceError code unsupported.
inline job_api::InventoryObservation observe_account_inventory(job_api::JobOperator& operator_client, const std::string& after, std::int64_t wait_ms) {
    job_detail::observe_bounds(after, wait_ms);
    return job_detail::inventory_observation([&] { return operator_client.observe_account_inventory(after, wait_ms); }, after);
}
template <class Service, class Transport>
job_api::InventoryObservation observe_account_inventory(BoundService<Service, Transport>& bound, const std::string& after, std::int64_t wait_ms) {
    return observe_account_inventory(*bound.operator->(), after, wait_ms);
}
}
