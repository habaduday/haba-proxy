# Proposal

## Why

The agent (`habapa`) can run on a server, but nothing installs it there yet: a person has to copy the binary, create the token and set up the service by hand. This change makes `habapm` do that over SSH, and makes `habapm` talk to the installed agent, so the complete path from the user's machine to a command running on the server works end to end before any real server setup is built on it.

## What Changes

- Add the command `habapm agent deploy`, which installs or upgrades the agent on a server over SSH and then checks that the agent is working.
- Add an SSH command runner to `habapm`, used to run commands and upload files on the server during deployment.
- Add a local server list that keeps, for each server, its address, SSH user, key, the pinned host key and the agent token.
- Add host-key pinning: on first connection the user confirms the server's key fingerprint, and later connections refuse to connect if the key has changed.
- Build the agent binary for amd64 and arm64 and embed both into `habapm`, with a flag to supply a different binary.
- Generate an API client from the agent's OpenAPI document and make it connect to the agent through the SSH connection.
- Add the command `habapm agent exec <operation>`, which starts an operation on a server's agent, waits for the job to finish and prints its output. Deployment uses it with `echo_ok` as the final check.
- Add the command `habapm agent status`, which reports the agent's version, server hostname, operating system and CPU architecture.
- Add an end-to-end test environment under `tests/e2e/`: a Docker Compose file that starts a fresh server with systemd and `sshd`, and tests that run `habapm` against it.

## Capabilities

### New Capabilities

- `server-inventory`: the local list of servers and what is stored for each: address, user, key, pinned host key and agent token.
- `ssh-access`: how `habapm` connects to servers over SSH, verifies the server's identity, runs commands and uploads files.
- `agent-deploy`: installing and upgrading the agent on a server, and the check that the installed agent works.
- `agent-client`: how `habapm` calls the agent's API through the SSH connection, waits for jobs and reports their output.

### Modified Capabilities

- None.

## Impact

- New code: `cmd/habapm` becomes a command-line application; `internal/application/agentclient` (generated client and the SSH-backed transport); `internal/application/deploy`; `internal/infrastructure/sshx`; `internal/infrastructure/inventory`; `tests/e2e` (the end-to-end tests and their Docker Compose environment).
- The OpenAPI document in `docs/openapi/openapi.yml` is also used to generate the `habapm` client, so the agent and the manager share one contract.
- New dependencies: a command-line framework, `golang.org/x/crypto/ssh`, and a pseudo-terminal library (`creack/pty`) used only by the end-to-end tests.
- The agent binary is built for amd64 and arm64, compressed with gzip and embedded into `habapm`. A separate make target produces `habapm`; the existing `make build` target is unchanged.
- Depends on the change `add-habapa-agent`, which provides the agent binary and the API document.
