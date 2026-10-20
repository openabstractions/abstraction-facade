# Outside job consumer

*For maintainers running the C++ job tests.*

This consumer makes job history, submit and reconcile calls through the
installed facade packages. `--runtime ENDPOINT --jobs KEY` runs admission and
prints the reconciled `AcceptanceResult` JSON once both receipts agree.
Configure with `-DOA_TEST_DOWNLOAD_REQUEST=ON` to add
`--execute ENDPOINT HTTP_URL KEY`. That mode builds a generated download
request, resolves job operations, submits under a caller-owned identity, observes
completion and copies the result. It prints `RESULT ` followed by the result
bytes in hexadecimal. The total client waiting budget is 15 seconds.

Install the aggregate `abstraction_facade` into an isolated prefix and configure
this directory with that prefix in `CMAKE_PREFIX_PATH`. The prefix carries
`abstraction_job_acceptance`, `abstraction_ipc` and
`abstraction_download_request`. Configuration fails when it imports a provider
or an embedded store.

Run the service fixture from `facade/go`:

    OA_CPP_EXECUTION_PROBE=/absolute/path/to/facade_jobs_consumer go test -v -run TestCppDurableHTTPExecution ./runtime

The Go fixture owns its private runtime, store and local HTTP server. The source
body spans several 64 KiB result chunks and includes every byte value.
