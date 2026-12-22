# Tasks

## 1. Project setup

- [x] 1.1 Add `github.com/habaduday/go-lib` and `github.com/stretchr/testify` as dependencies and `ogen` and `mockery` as `go tool` dependencies; verify `go mod tidy` and `go build ./...` succeed
- [x] 1.2 Create `docs/embed.go` embedding `docs/openapi/openapi.yml` and an empty `docs/openapi/openapi.yml`; verify `go build ./...` succeeds
- [x] 1.3 Add the `.mockery.yml` configuration for mocks of `internal/domain` interfaces, generated into `internal/domain/testutil`; verify `go tool mockery` runs and produces no errors

## 2. Agent configuration

- [x] 2.1 Implement the agent configuration struct in `internal/domain/config.go` with the environment variables and defaults from the design, loaded through the go-lib configuration loader; verify a unit test shows the defaults applied when only the token is set and overrides applied when values are set
- [x] 2.2 Make the configuration fail to load when the API token is empty; verify a unit test covers the missing-token error and the present-token case

## 3. Command executor

- [x] 3.1 Implement the local command executor in `internal/infrastructure/command`: argument-list execution without a shell, a minimal environment with a standard `PATH`, capture of combined output, exit code and error reporting; verify unit tests cover a successful command, a non-zero exit, shell syntax passed through unchanged, and a missing program
- [x] 3.2 Add the output limit to the executor: keep the first part of the output up to the limit and mark the result as truncated; verify a unit test runs a command that exceeds a small limit and checks the truncated flag and the kept output
- [x] 3.3 Run commands in a new process group and stop the whole group on timeout or cancellation; verify a unit test runs a command that starts a child process, cancels it, and checks that the child is no longer running, and another test checks the timeout error

## 4. Job store and runner

- [x] 4.1 Define the job model, status values and the `JobStore` interface in `internal/domain/jobs.go`; verify the package builds and mocks are generated for the interface
- [x] 4.2 Implement the in-memory job store in `internal/infrastructure/jobstore` with create, get, output append and read-by-offset, status updates and deletion of finished jobs; verify unit tests cover each operation, including a read with an offset beyond the end
- [x] 4.3 Implement the job runner in `internal/domain/jobrunner.go`: create a queued job, start it when no running job shares a lock, run it to a terminal status, cancel queued and running jobs; verify unit tests cover the lifecycle of a successful job, a failing job, serialization of two jobs sharing a lock, and a job with no lock running during another job
- [x] 4.4 Add cancellation of running jobs to the runner by cancelling the context passed to the operation and recording the `canceled` status; verify a unit test cancels a running job and checks its final status and that the operation stopped
- [x] 4.5 Add the retention sweep to the runner: remove finished jobs older than the retention period and, above the maximum number of jobs, remove the oldest finished jobs first, never queued or running ones; verify unit tests cover expiry and the maximum with queued and running jobs present

## 5. Operations

- [x] 5.1 Define the operation definition and catalog in `internal/domain/operations.go`: name, lock set and run function; verify the package builds
- [x] 5.2 Implement the `echo_ok` operation with no locks, running `echo` with the argument `OK` through the executor; verify a unit test runs the operation and checks exit code 0 and output `OK`

## 6. API contract and generation

- [x] 6.1 Add `.ogen.yml` in `internal/application/api` enabling server generation and convenient errors, and the `go:generate` directive in `router.go`; verify `go generate ./internal/application/api/...` runs without errors on an empty spec
- [x] 6.2 Write `docs/openapi/openapi.yml` with bearer security at the root and the `/ping` operation without security, plus the job, operation and info schemas from the specs; verify `go generate ./internal/application/api/...` succeeds and the generated security handler is present
- [x] 6.3 Add the job endpoints to the document: start operation with a 202 response, get job, read job output with an offset parameter and 422 on an invalid offset, cancel job with 202 and 409, and 404 for an unknown job; verify `go generate` succeeds and the generated router exposes every route
- [x] 6.4 Add the `echo_ok` start endpoint and the info endpoint with the operation list; verify `go generate` succeeds and the generated interfaces contain both operations

## 7. API implementation

- [x] 7.1 Implement the security handler with a constant-time token comparison in `security.go`; verify unit tests cover a matching token, a mismatching token and an empty presented token
- [x] 7.2 Implement the API handler in `handler.go`: start operation, get job, read output, cancel job and info, with `NewError` mapping domain errors to 404, 409 and 422 and everything else to a generic 500; verify unit tests cover each endpoint and each error mapping using the mocked job service

## 8. Agent entry point

- [x] 8.1 Implement `cmd/habapa/main.go`: load configuration, create the logger, build the go-lib server with the embedded OpenAPI document, mount the generated router, start the runner's retention sweep and run until a termination signal, then shut down gracefully; verify `go build -o bin/habapa ./cmd/habapa` succeeds
- [x] 8.2 Start the go-lib server with the listen address from the agent configuration and with metrics, tracing and the debug profiler disabled; verify a unit test or a startup check shows the server bound to the configured address and no metrics port opened
- [x] 8.3 Verify manually that the agent refuses to start without a token and that, with a token, `GET /ping` answers without a token, an operation request without a token returns 401, and `POST /operations/echo_ok` with the token returns 202 and the job finishes with output `OK`

## 9. Documentation

- [x] 9.1 Update the package-organization section of `AGENTS.md` with the agent packages and the `go generate` commands; verify the listed paths exist

## 10. Review remediation

Apply these fixes to the existing implementation without changing the proposal's scope. Panic-recovery error formatting (review finding 4) is explicitly excluded. Preserve the existing public API unless a task below specifies otherwise. Follow the repository instructions: do not run tests unless the user explicitly asks for them in the implementation session.

### 10.1 Finish cancellation only after the operation stops

- [x] 10.1.1 In `internal/domain/jobrunner.go`, stop publishing `JobStatusCanceled` and `FinishedAt` synchronously from `Cancel` for a running job. Record the cancellation request, call the operation's cancel function, and return the job without presenting it as finished. Keep queued-job cancellation immediate, and reject requests for finished or already-canceling jobs with `ErrJobFinished`. Add an internal canceling state or request marker without exposing a new public job status.
- [x] 10.1.2 Finalize a canceled running job in `execute` only after `op.Run` has returned. Set `FinishedAt` at that point, clear cancellation bookkeeping, and release the job's locks only afterward. Preserve the guarantee that a finished job never changes status, including when a cancel request races with successful completion.
- [x] 10.1.3 Add regression tests with an operation whose exit is delayed after context cancellation: immediately after `Cancel`, the job must not expose a terminal status; only after the operation exits may it expose `canceled`. Also verify that a conflicting queued job remains queued until the canceled operation has actually exited, and that queued-job cancellation and repeated-cancellation behavior remain correct.

### 10.2 Stop background work during agent shutdown

- [x] 10.2.1 Add an explicit `JobRunner.Shutdown(ctx)` lifecycle method. Make it atomically stop accepting new jobs and scheduling queued jobs, cancel every active operation, and wait for all operation goroutines to exit or for the supplied context to expire. Use a runner-owned context for new operations and a `sync.WaitGroup` (or equivalent) for completion tracking; coordinate it with `Cancel` and `execute` without racing or deadlocking.
- [x] 10.2.2 Define and test the post-shutdown behavior: new starts fail without creating a job, no queued operation starts during shutdown, active operations receive cancellation, and their final job states are persisted before `Shutdown` returns successfully. A shutdown deadline must be returned as an error rather than silently discarded. Avoid draining queued jobs by running them.
- [x] 10.2.3 In `cmd/habapa/main.go`, register runner shutdown with the existing closer alongside `srv.Shutdown`, and propagate shutdown errors instead of only logging them in the deferred cleanup. Use a single coordinated shutdown deadline appropriate for both the HTTP server and runner. Keep retention-sweep cancellation and avoid scheduling more work after runner shutdown begins.
- [x] 10.2.4 Add focused runner lifecycle and entry-point tests, using fake operations and HTTP lifecycle hooks rather than sleeping for arbitrary durations. Cover shutdown with an active operation, concurrent start/shutdown, shutdown timeout, and no new operation starting after shutdown. Verify termination of a real child process only when tests have been explicitly authorized.

### 10.3 Align outer-server authentication and the health contract

- [x] 10.3.1 In `cmd/habapa/main.go`, add the `restapi.WithMiddlewares` middleware anticipated by `design.md` so `/docs` and every path beneath it require the configured bearer token, while `/ping` remains public. Reuse `SecurityHandler` for token validation rather than maintaining a second comparison implementation. Parse the `Authorization` header with the same case-insensitive `Bearer` semantics as the generated security handler, and return the common JSON 401 error without invoking the protected handler on failure. Do not edit generated files.
- [x] 10.3.2 Resolve the duplicate health handlers: go-lib serves its own `/ping` before the mounted generated router. Keep the go-lib health route, and update `docs/openapi/openapi.yml` so `PingResponse` accurately includes the actual `service`, `version`, and `hostname` fields alongside `status`. Remove the unreachable handwritten ping handler if it is no longer needed, regenerate the server, and keep generated code committed.
- [x] 10.3.3 Add integration tests through an assembled `restapi.Server`, not just `api.NewRouter`: `/ping` succeeds without a token and matches the OpenAPI schema; `/docs` and `/docs/openapi.json` reject missing and incorrect tokens with JSON 401 responses and accept the correct token; authenticated operation and job routes still work. Ensure the OpenAPI generator accepts the updated response schema.

### 10.4 Preserve output and surface storage failures

- [x] 10.4.1 In `internal/infrastructure/command/executor.go`, propagate `boundedBuffer.sink.Write` failures. Apply the writer contract correctly even when only part of a chunk fits within the output limit: a sink accepting only the retained prefix is not a short write, but a sink returning an error must be surfaced. Stop the process group when output delivery fails, wait for process cleanup, and return the sink error rather than silently succeeding. Keep the existing truncation behavior when the sink is healthy.
- [x] 10.4.2 Prevent any unbounded output path: all job output must continue to pass through the executor's bounded writer before reaching the store. Do not solve sink failures by buffering discarded output in memory or by writing untruncated output directly to the job store.
- [x] 10.4.3 In `internal/domain/jobrunner.go`, handle final `store.Get` and `store.Update` errors explicitly. Ensure a failed final update does not leave a job indefinitely presented as running or leave locks permanently held. Retry transient finalization failures with a bounded, context-aware policy and surface an error through an appropriate runner/logger hook if the job cannot be finalized; do not ignore the failure with `_ =`. Preserve cancellation and lock-release behavior on every path.
- [x] 10.4.4 Make scheduler store failures observable instead of silently returning from `scheduleLocked`, and avoid repeated hot scheduling loops on a persistent store failure. Keep the current in-memory store interface unless a small extension is necessary for atomic state transitions. Document any such extension and update mocks if interfaces change.
- [x] 10.4.5 Add tests with failing writers and fake stores: sink failure is returned and terminates the command, finalization failure is surfaced and retried according to the chosen policy, and scheduling errors are observable. Verify that lock cleanup and cancellation still complete after store failures. Use generated mocks only for existing interfaces and regenerate them with `go tool mockery` if an interface changes.

### 10.5 Report signal termination as failure

- [x] 10.5.1 In `Executor.Run`, do not return a nil error for an `exec.ExitError` whose `ExitCode()` is negative. Retain any exit code supplied by the operating system, include captured output, and return a descriptive abnormal-termination error. Continue to return a nil executor error for ordinary non-zero exits so the operation can interpret them, and preserve explicit cancellation and timeout errors.
- [x] 10.5.2 Add a regression test for a process terminated by a signal without using the executor's cancellation path. Assert an error is returned and the job cannot be reported as successful merely because the executor returned a negative exit code.

### 10.6 Report truncation while output is streaming

- [x] 10.6.1 Record truncation in job storage as soon as `boundedBuffer` reaches its limit, not only when `execute` receives the final `OperationResult`. Keep incremental offsets based solely on retained bytes: dropped output must never increase the returned offset or make previously returned offsets invalid. Ensure concurrent output readers and job completion cannot lose the truncation flag.
- [x] 10.6.2 Prefer a small operation/output observer owned by the runner or a narrowly scoped extension to the output-store contract. Avoid a racy pattern in which final job metadata overwrites an earlier truncation update. If the `JobStore` interface changes, update all implementations and regenerate mocks.
- [x] 10.6.3 Add a running-job regression test that produces more output than the configured limit and then remains running: an output request must already report `truncated: true`, the retained prefix and next offset must remain correct, and the flag must remain set after completion. Keep the existing bounded-memory and continuation-after-truncation behavior.

### 10.7 Final review and verification

- [x] 10.7.1 Review the completed changes against `proposal.md` and all four delta specs. Confirm that running-job cancellation has a well-defined observable status, shutdown cannot launch queued work, output stays bounded, and no unrelated panic-recovery change was introduced.
- [x] 10.7.2 Run `go fmt` on changed Go files, `go vet ./...`, and `go build ./...`. Run `go generate ./internal/application/api/...` after the health-schema change and `go tool mockery` if interfaces changed; inspect generated diffs for unrelated churn.
- [x] 10.7.3 Do not run the test suite unless the user explicitly asks in the implementation session. When authorized, run the focused new tests first, then `go test -race ./...`; report the exact results and any tests not run. Manually exercise the assembled agent for tokenless `/ping`, protected `/docs`, cancellation completion, and shutdown with an active operation when the user authorizes runtime verification.

## 11. Streaming execution refactor

- [x] 11.1 Replace writer-based operation and command interfaces with an `Execution` stream that exposes combined output through `io.ReadCloser` and completion through `Wait`; remove duplicate buffered output and per-command truncation metadata. Make `echo_ok` return the command execution directly.
- [x] 11.2 Implement `CommandExecutor.Start` with fixed-path lookup, a minimal environment, an explicit output pipe, process-group cancellation, timeout and signal classification, and idempotent close/wait cleanup. Closing an active execution must terminate and reap its process group.
- [x] 11.3 Give the job runner sole ownership of output draining and one bounded output budget per job across all command invocations. Preserve incremental offsets, immediate truncation reporting, store-error propagation, and cancellation/lock/finalization semantics.
- [x] 11.4 Regenerate the command-executor mock and update operation, runner and command tests for streaming output and explicit completion. Add regression coverage for output before completion, early close, sink failure, multiple commands sharing a job limit, and truncation remaining visible during execution.
- [x] 11.5 Format changed files, run `go vet ./...` and `go build ./...`, and review the diff for resource cleanup and unchanged HTTP behavior. Do not run tests unless the user explicitly asks in the implementation session.
