# Tasks

## 1. Command-line skeleton

- [ ] 1.1 Add the command-line framework as a dependency and turn `cmd/habapm/main.go` into an application with an empty `agent` and an empty `server` command group and a `--version` flag; verify `go build -o bin/habapm ./cmd/habapm` succeeds and `bin/habapm --version` prints the version
- [ ] 1.2 Make command errors print to standard error as one plain line without a timestamp or a stack trace, and stop the root command from printing usage text when a command fails; verify a unit test runs a failing command and checks the standard error text and that standard output and the usage text stay empty

## 2. Server list

- [ ] 2.1 Add the server entry model and the inventory interface (add, get, list, remove, update of a server) to `internal/domain`, with the manager's sentinel errors in the existing `errors.go`, and register the interface in `.mockery.yml`; verify the package builds and the mock is generated into `internal/domain/testutil`
- [ ] 2.2 Implement the JSON file inventory in `internal/infrastructure/inventory/file.go` with add, get, list, remove and update, rejecting a duplicate name and creating the file with user-only permissions; verify unit tests cover an empty list, adding and reading back a server, a duplicate name, removal, and the file permission bits
- [ ] 2.3 Place the server list at `habapm/config.json` under the directory returned by Go's standard user configuration directory function, with no per-system code; verify a unit test covers `XDG_CONFIG_HOME` set and not set on this Linux machine (the macOS and Windows locations come from the same standard function and are not exercised here)
- [ ] 2.4 Implement name resolution (a given name, the single server when the name is omitted, an error listing the available names otherwise); verify unit tests cover all three cases and an unknown name
- [ ] 2.5 Add the commands `habapm server list` and `habapm server remove <name>`; verify unit tests cover the printed fields, that no token or key content is printed, and that removal makes no connection

## 3. SSH access

- [ ] 3.1 Implement connection setup in `internal/infrastructure/sshx/connect.go`: load the private key from the stored path, connect to the stored address and port as the stored user, and use the pinned key when one is stored; verify unit tests cover a missing key file and a changed host key being refused, using an in-process SSH server
- [ ] 3.2 Implement fingerprint confirmation for a server without a pinned key: fetch the key on a connection that runs no command, show the SHA256 fingerprint, and store the key only when the user confirms; verify unit tests cover an unknown server prompting and storing on confirmation, stopping without storing on rejection, and failing without a prompt when no terminal is attached
- [ ] 3.3 Implement the command runner `Run` in `internal/infrastructure/sshx/run.go` with per-argument shell quoting and a result that tells apart success, a non-zero exit status and a command ended by a signal; verify unit tests cover arguments with spaces, quotes, `$`, backticks and newlines arriving unchanged, a zero exit status, a non-zero exit status with its output, and a command terminated by a signal reported with the signal name, using an in-process SSH server
- [ ] 3.4 Add privilege escalation to the runner, decided for each command: run as root directly when the user is root and prefix with `sudo -n --` otherwise; verify unit tests cover both cases and the error reported when `sudo` refuses to run without a password
- [ ] 3.5 Implement `Upload` in `internal/infrastructure/sshx/upload.go`: stream the content from a reader to the command's standard input, write to a temporary file in the destination directory, check that the file has exactly the expected size, then set owner and mode and rename over the destination, removing the temporary file when the size differs; verify unit tests cover the content, owner and mode of an uploaded file, that a stream that ends early leaves no file at the destination, and that a failed upload leaves no file at the destination

## 4. Agent binary embedding

- [ ] 4.1 Add the `go:generate` directive in `internal/agentbin/gen.go` and write the generator in `internal/agentbin/gen/main.go`: exit at once unless `HABAPM_BUILD_AGENT` is set, otherwise build `habapa` for `linux/amd64` and `linux/arm64` with CGO disabled, compress each binary with gzip into `dist`, and write `embed_gen.go` with the embed directives and an accessor by architecture that also gives each binary's decompressed size; verify that `go generate ./internal/agentbin` without the variable creates nothing and exits 0, and that with the variable it produces both compressed binaries and the embed file in the package directory, and that each compressed file decompresses to a working agent binary
- [ ] 4.2 Add `internal/agentbin/embed_gen.go` and `internal/agentbin/dist` to `.gitignore`, and `internal/application/agentclient/gen/**` to the generated-code rule in `.gitattributes`; verify `git status` stays clean after the generator has run
- [ ] 4.3 Add the `Makefile` target `build-habapm` that sets `HABAPM_BUILD_AGENT`, runs the generator and builds `habapm` into `bin/habapm`; verify `make build-habapm` produces a binary that contains both compressed agent binaries, that `make generate` still finishes without creating them, and that `make build` passes on a fresh checkout before the generator has run
- [ ] 4.4 Add a CI step that runs `make build-habapm` after the build step; verify the workflow file contains the step in that order

## 5. Agent client

- [ ] 5.1 Add the client generator configuration in `internal/application/agentclient/.ogen.yml` and the `go:generate` directive that generates the client from `docs/openapi/openapi.yml` into `gen`; verify `go generate ./internal/application/agentclient/...` succeeds and the generated client has a method for every operation in the document
- [ ] 5.2 Implement the transport in `internal/application/agentclient/client.go`: an HTTP client that dials every connection through the SSH connection to `127.0.0.1:7700`, adds the server's token to every request and sends the `habapm` version header, with the HTTP client's own timeout fields left at zero; verify unit tests cover a request reaching a test server through the tunnel with the token and version headers set, and that the transport sets no client or transport timeout
- [ ] 5.3 Give every request a deadline from its context, in place of the HTTP timeouts; verify a unit test sends a request to a server that never answers and checks that it fails with the context's deadline error
- [ ] 5.4 Add the version check: read the agent's version from the info endpoint and fail on a mismatch with the `habapm` version unless the mismatch is allowed; verify unit tests cover matching versions, a mismatch failing with both versions in the error, and a mismatch allowed
- [ ] 5.5 Add the operation table in `internal/application/agentclient/operations.go`, mapping each operation name to a call of the matching generated client method, with `echo_ok` as its first row; verify a unit test covers a known name starting the right operation and an unknown name returning an error that lists the known names without a request being sent
- [ ] 5.6 Implement waiting for a job: poll its status, print output from the last offset as it grows, and finish on a final status; verify unit tests cover output printed while a job is still running, a succeeded job, a failed job and a canceled job, using a fake agent

## 6. Deploy command

- [ ] 6.1 Implement the server check in `internal/application/deploy`: Linux with systemd, tested by `uname -s` and the existence of `/run/systemd/system`; verify unit tests cover a supported server and each unsupported case, with nothing installed
- [ ] 6.2 Implement architecture detection and binary selection (`x86_64` to amd64, `aarch64` to arm64, the `--agent-bin` override), and reject a file in gzip format given with `--agent-bin` with an error saying the custom agent binary must be uncompressed; verify unit tests cover both architectures, an unsupported one, the override, and the gzip rejection
- [ ] 6.3 Stream an embedded agent binary into the upload through a gzip reader, so the decompressed binary is never written to local disk or held in memory as a whole; verify a unit test checks that the bytes sent to the server equal the decompressed content of the embedded file, and that a truncated compressed stream fails the upload before the destination is replaced
- [ ] 6.4 Implement token handling: generate a random token on first deployment and keep it on later ones; verify unit tests cover a first deployment creating and storing a token and a repeated deployment keeping it
- [ ] 6.5 Write `/etc/habapa/agent.env` with `HABAPA_LISTEN_ADDR=127.0.0.1:7700` and the token, with mode `0600` owned by root, write the systemd unit from the design, and run `daemon-reload`, `enable` and `restart` in that order; verify unit tests cover the file content, mode and owner, the unit text, and the exact commands in order
- [ ] 6.6 Implement the final check of the deployment: wait for the agent to answer, run `echo_ok` and require exit code 0 and output `OK`; verify unit tests cover success, the agent not answering within the wait period, and a failing check job
- [ ] 6.7 Add interruption handling to the deployment: when the command is interrupted, the command in progress is cancelled and no further step runs; verify a unit test interrupts during a step and checks that later steps did not run
- [ ] 6.8 Add the command `habapm agent deploy <name>` with the connection flags and `--agent-bin`, adding a new server to the list or using a stored one; verify unit tests cover deploying to a new server and to a known one, and that a failure in any step stops the deployment with the server's name in the error

## 7. Agent commands

- [ ] 7.1 Add the command `habapm agent exec <operation>` with `--allow-version-mismatch`; verify unit tests cover a successful `echo_ok` printing `OK` and exiting 0, a failed job exiting non-zero, an operation name `habapm` does not know being reported without a connection, and an operation the agent does not have
- [ ] 7.2 Add interruption handling to `agent exec`: on interrupt, ask the agent to cancel the job, wait briefly for it to stop, then exit; verify a unit test covers an interrupted job sending the cancel request
- [ ] 7.3 Add the command `habapm agent status` with `--allow-version-mismatch`; verify a unit test covers the printed version, hostname, operating system, CPU architecture and operation names
- [ ] 7.4 Add the command `habapm agent forget-key <name>`; verify a unit test covers the pinned key being cleared and the next connection asking for confirmation
- [ ] 7.5 Add clear error output: the server's name with the agent's error message, and a hint to deploy the agent when it is not reachable or rejects the token; verify unit tests cover an agent error response, an unreachable agent and a rejected token

## 8. Documentation

- [ ] 8.1 Update the package-organization and code-generation sections of `AGENTS.md` with the manager packages, `make build-habapm` and the note that `make generate` does not rebuild the agent binaries; verify the listed paths exist
- [ ] 8.2 Document the commands in `README.md`: building `habapm`, deploying the agent, running an operation and showing the status; verify each documented command exists in `bin/habapm --help`
- [ ] 8.3 Add `/habapm` and `/bin/` to `.gitignore` if they are not already covered; verify `git status` does not list a `habapm` binary built in the repository root or in `bin/`
