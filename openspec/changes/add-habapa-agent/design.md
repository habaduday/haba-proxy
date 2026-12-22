# Design

## Context

See `proposal.md` for motivation and `specs/` for the required behavior.

Current state of the repository:

- `go.mod` declares module `github.com/habaduday/haba-proxy` with no dependencies.
- `cmd/habapm/main.go` is a placeholder that prints a greeting.
- `openspec/specs/` is empty: this change introduces the first capabilities.

Constraints that shape the approach, found by reading the dependencies:

- `github.com/habaduday/go-lib` (v1.3.3) provides `config` (environment-based configuration), `observability` (zap logger, metrics, tracing), `closer` (graceful shutdown) and `http/restapi` (chi server with request logging, metrics, tracing, panic recovery, `/ping` and optional Swagger UI). It has nothing for running commands, SSH or jobs.
- `restapi.Server` sets a write timeout of 15 seconds and offers no option to change it. A request that waits for long work would be cut off, so operations must run outside the request.
- go-lib's default configuration listens on `0.0.0.0` and starts a metrics server on `0.0.0.0:8081`. Both defaults are wrong for the agent.
- go-lib's configuration loader applies an environment default to every field left at its zero value, so a struct that embeds go-lib's configuration and pre-sets a field does not keep that pre-set value.
- go-lib's request log entry records method, path, status, client address and user agent; it does not record headers.
- `ogen` generates a security handler for an `http` `bearer` security scheme. With convenient errors enabled, security failures and request decoding failures are passed to the handler's `NewError`, which decides the HTTP status and body.

Reference for layout and conventions: `example-site` in `vitalyshatskikh/crawler-temporal-demo`: one OpenAPI document under `docs/openapi/` embedded into the binary, a generated server package with `go:generate`, `domain/` for services, interfaces and sentinel errors, and `mockery` for test mocks.

## Goals / Non-Goals

**Goals:**

- A `habapa` binary that can be built, configured from environment variables and run as a service.
- An HTTP API whose contract is defined once in OpenAPI and from which both the server (this change) and the client (follow-up change) are generated.
- A job runner that operations plug into without touching the API layer.
- A command executor that is safe to reuse for every later operation.

**Non-Goals:**

- Any change to `habapm`.
- Installing `habapa` on a server, running it under `systemd`, or any SSH-related work (follow-up change).
- Persisting jobs across restarts, or exposing jobs and metrics remotely.
- Operations other than `echo_ok`.
- Non-Linux operating systems for the agent.

## Decisions

### 1. Separate binary and its own configuration struct

`habapa` lives in `cmd/habapa` as a binary separate from `habapm`.

Configuration is a struct in `internal/domain` that embeds the go-lib configuration for logging and adds the agent's own fields with safe defaults:

| Variable | Default | Purpose |
|---|---|---|
| `HABAPA_LISTEN_ADDR` | `127.0.0.1:7700` | API listen address |
| `HABAPA_API_TOKEN` | none | API token, mandatory |
| `HABAPA_JOB_RETENTION` | `1h` | How long finished jobs are kept |
| `HABAPA_JOB_MAX` | `1000` | Maximum number of jobs kept |
| `HABAPA_OUTPUT_LIMIT` | `1048576` | Maximum captured output per job, in bytes |

Loading goes through `config.LoadInto`. The loader is then told to apply the go-lib environment defaults with the metrics server disabled and the listen address ignored, because the agent serves on `HABAPA_LISTEN_ADDR` instead.

Rationale: the agent must run with a small set of environment variables and must never pick up go-lib's insecure defaults. Embedding the whole go-lib configuration would bring the PostgreSQL and Sentry settings, which the agent does not use.

Alternative considered: embedding the full go-lib `Config` and overriding values after loading. Rejected because the loader fills every zero-valued field from the environment, which makes an override written in code unreliable.

### 2. go-lib server with metrics disabled, mounted under a generated router

The server is built with `restapi.New` using:

- `restapi.WithLogger`
- `restapi.WithOpenAPI`, serving the Swagger UI at `/docs` from the embedded spec
- `restapi.WithMiddlewares` for the token check middleware

Metrics and tracing are disabled through configuration. The debug profiler is disabled.

go-lib's `/ping` remains the health check. It answers without a token, as the API spec requires.

Rationale: reusing go-lib gives request logging, panic recovery, the health check and the Swagger UI without writing them.

### 3. OpenAPI as the single source of the API, generated with ogen

`docs/openapi/openapi.yml` defines the API and is embedded with `go:embed`, as in the reference project. A `go tool ogen` command generates the server into `internal/application/api/gen`. The generator configuration enables `paths/server` and `ogen/unimplemented` and turns on convenient errors.

Bearer security is declared once at the root of the document and is overridden with an empty security list on `/ping` only, so every operation other than the health check requires the token by construction.

Rationale: the same document generates the `habapm` client later, so the two programs cannot disagree about the contract. Declaring security in the document means no operation can be added without the token check.

Alternative considered: hand-written HTTP handlers. Rejected because the client would then be written by hand too and the two could drift.

### 4. Token check in a generated security handler, with a constant-time comparison

The generated `SecurityHandler` implementation compares the presented token with the configured token using `crypto/subtle.ConstantTimeCompare` on equal-length inputs and returns an error on mismatch. go-lib's log formatter does not log headers, so the token does not appear in request logs.

Rationale: putting the check in the security handler keeps it out of every handler method and makes a missing check impossible for new operations.

### 5. In-memory job store with lock-based serialization

Jobs are kept in memory behind a `JobStore` interface in `internal/domain`, with an in-memory implementation in `internal/infrastructure/jobstore`. Later changes can replace the implementation without touching the API.

Each operation declares the locks it needs (a set of strings; `echo_ok` declares none). When a job is created it is `queued`. A scheduler starts a queued job when no running job holds any of the same locks. `echo_ok` therefore runs immediately even while a long installation is in progress.

Output is captured into a bounded buffer per job. Reads take an offset and return the bytes from that offset and the new end offset. An offset beyond the current size is rejected with 422.

Finished jobs are removed by a periodic sweep, by retention time and by the maximum-job cap, never removing queued or running jobs.

Rationale: the lock set is the smallest rule that prevents package-manager conflicts while letting health checks and independent operations run.

Alternatives considered:

- A single strict queue. Rejected because a health check would wait behind a long installation.
- No limit on output. Rejected because a misbehaving command could exhaust server memory.

### 6. Commands as argument lists without a shell, run in their own process group

The executor in `internal/infrastructure/command` wraps `os/exec`:

- `argv[0]` is the program and the rest are its arguments; no shell is involved.
- The command runs in a new process group so that stopping it can reach every process it started.
- Both output streams are exposed through the returned execution's `io.ReadCloser`. The execution's `Wait` method reports its exit code and error after the caller drains the stream. Closing an unfinished execution stops and reaps its process group.
- The job runner drains output into one bounded buffer per job. When the limit is reached, it keeps the prefix, discards later bytes while continuing to drain the command, and marks the job as truncated.
- A timeout is enforced with a context deadline. On timeout or cancellation the whole process group receives a kill signal.
- The environment is fixed to a minimal set with a standard `PATH`.

Rationale: argument lists remove shell quoting and injection problems, and a process group is the only reliable way to stop everything a command started.

### 7. Operations register in a catalog

Operations register themselves in an operation catalog that maps an operation name to its definition: its lock set and the function that runs it. The API handlers look up the operation by name from the route and create a job for it.

The `echo_ok` operation runs the argument list `echo`, `OK` through the executor.

Rationale: adding an operation later means adding a definition and its endpoint, without changing the job runner or the API framework.

### 8. Error mapping

Domain errors are sentinel errors in `internal/domain`. The handler's `NewError` maps them:

| Domain error | HTTP status |
|---|---|
| job not found | 404 |
| job already finished | 409 |
| invalid offset | 422 |
| security failure | 401 |
| anything else | 500 with a generic message |

Unexpected errors are logged with their details; the response carries only a generic message.

### 9. Package layout

```
cmd/habapa/main.go                 entry point: config, logger, server, graceful shutdown
docs/openapi/openapi.yml           API contract, embedded
docs/embed.go
internal/domain/
  config.go                        agent configuration and validation
  errors.go                        sentinel errors
  jobs.go                          Job model, statuses, JobStore interface
  jobrunner.go                     scheduler: queues, locks, cancellation
  operations.go                    Operation definition and catalog
  testutil/                        generated mocks
internal/application/api/
  .ogen.yml                        generator configuration
  router.go                        go:generate directive; builds the generated server
  handler.go                       implements the generated Handler interface
  security.go                      token check
  gen/                             generated code
internal/infrastructure/command/
  executor.go                      local command executor
internal/infrastructure/jobstore/
  memory.go                        in-memory job store
```

The existing `cmd/habapm` stays as it is.

## Risks / Trade-offs

- [Jobs are lost when the agent restarts] → Accepted for now. The store is behind an interface so persistence can be added later. A restart during a long operation leaves no record of it; the client can detect this by a 404 on the job.
- [Output beyond the limit is dropped] → The result is marked as truncated. The limit is configurable.
- [15-second write timeout in go-lib's server] → All operations run as jobs, and every endpoint answers immediately.
- [A client that can reach the loopback interface and the token can run operations] → The listener is loopback-only, the token is mandatory and operations are limited to the catalog. Arbitrary command execution is not part of the API.
- [Lock rules for future operations must be chosen carefully] → Each operation declares its locks explicitly; the rule is visible in one place per operation.
- [Generated code is large] → It is confined to `gen/` packages and excluded from linting like other generated files.
- [Token appears in process environment] → Accepted for this change. The systemd unit in the follow-up change will load it from a file with restricted permissions.

## Migration Plan

No deployment yet: this change only adds the binary. Follow-up change installs it.

## Open Questions

- Port `7700` is a provisional default. It will be confirmed when the install procedure is designed.
