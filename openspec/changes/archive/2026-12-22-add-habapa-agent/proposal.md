# Proposal

## Why

`habapm` needs a program on each proxy server that performs the server-side work (installing Docker and WireGuard, configuring proxies) on request. Nothing exists yet: the repository only contains a placeholder `habapm` entry point. This change delivers the first piece, the agent `habapa`, with the smallest possible operation so that the whole request path can be verified before any real server setup is built on it.

## What Changes

- Add a second binary, `habapa` (proxy agent), that runs as a long-lived HTTP service on a server and performs a fixed catalog of named operations.
- Add the agent's HTTP API, described in OpenAPI and served on the loopback interface only: one start endpoint per operation, job status, job output, cancel, and agent info.
- Protect the API with a bearer token; the agent refuses to start without one.
- Add background job handling: every operation runs as a job with a documented lifecycle, bounded output, cancellation, locking between jobs and retention.
- Add the first operation, `echo_ok`, which runs `echo OK` and serves as the end-to-end check.
- Add a local command executor used by operations: argument-list execution without a shell, timeouts, whole-process-tree termination and output capture.
- No changes to `habapm` in this change.

## Capabilities

### New Capabilities

- `agent-api`: how a client reaches the agent and is authenticated: loopback-only listener, mandatory token, error response format, health and info endpoints.
- `agent-jobs`: lifecycle and management of background jobs: start, status, output retrieval, cancellation, locking between jobs and retention.
- `agent-operations`: the catalog of named operations the agent can run and how each is started; the `echo_ok` operation.
- `command-execution`: how the agent runs local programs for operations: argument-list execution without a shell, timeouts, process-tree termination and output capture.

### Modified Capabilities

- None.

## Impact

- New code: `cmd/habapa`, `docs/openapi/openapi.yml` (embedded), `internal/domain`, `internal/application/api` (generated server and handlers), `internal/infrastructure/command`, `internal/infrastructure/jobstore`.
- New dependencies: `github.com/habaduday/go-lib` (configuration, logging, graceful shutdown, HTTP server), `github.com/ogen-go/ogen` as a `go tool` for code generation, `github.com/vektra/mockery/v3` as a `go tool` for test mocks, `github.com/stretchr/testify` for tests.
- Shared contract: the OpenAPI document will also be used to generate the `habapm` client in the follow-up change, so its operation IDs and schemas are part of the contract between the two programs.
- `AGENTS.md` package-organization section is updated for the new layout.
