# Design

## Context

See `proposal.md` for motivation and `specs/` for the required behavior.

This change builds on `add-habapa-agent`, which is implemented and archived. What it provides, as found by reading the code:

- The agent binary `habapa` is built from `cmd/habapa`. Its version is the constant `domain.Version`.
- The API contract is `docs/openapi/openapi.yml`. Bearer security is declared at the root and removed only on `/ping`. Operations: `getInfo`, `startEchoOk`, `getJob`, `getJobOutput`, `cancelJob`.
- The agent configuration in `internal/domain/config.go`: `HABAPA_LISTEN_ADDR` (default `127.0.0.1:7700`), `HABAPA_API_TOKEN` (mandatory) and the job settings. The listen address must be a loopback address, or the agent refuses to start.
- The agent reports `runtime.GOOS` and `runtime.GOARCH` on the info endpoint. For a cross-compiled binary these are `linux` and `amd64` or `arm64`.
- A job's status is one of `queued`, `running`, `succeeded`, `failed`, `canceled`.
- The repository has a `Makefile` (`build` runs `go build ./...`, `generate` runs `go generate ./...`) and a CI workflow that runs `make build`, lint and tests.
- `cmd/habapm/main.go` is a placeholder that prints a greeting. It reports errors through the standard library logger.

Facts found by reading the libraries, which shape the approach:

- `golang.org/x/crypto/ssh` reports an unknown host key and a changed host key as different errors. `KeyError` with an empty `Want` means the server is unknown. `ssh.FingerprintSHA256` produces the fingerprint to show the user.
- An SSH server can refuse to set environment variables for a command. Debian and Ubuntu allow only `LANG` and `LC_*` by default.
- An SSH command is one string that the remote shell parses. There is no argument list.
- A remote command can end in two ways: with an exit status, or because a signal terminated it. In the second case there is no exit status.
- A connection opened through an SSH channel does not support deadlines. Its `SetDeadline`, `SetReadDeadline` and `SetWriteDeadline` methods always return an error. The Go HTTP client applies deadlines when its `Timeout` field is set, so that field must stay at zero for requests sent through the tunnel.
- `net/http.Transport` takes a custom dial function, and the generated ogen client takes any HTTP client. So the generated client can be used unchanged over the SSH connection.
- The generated client has one typed method per operation, such as `StartEchoOk`. There is no method that starts an operation by name.
- `systemd`'s `NoNewPrivileges=yes` stops a service and its children from gaining privileges when they run a program. `ProtectSystem=strict` makes the whole file system read-only except for listed paths. Both would break an agent whose purpose is installing software.
- The Go toolchain can build `linux/amd64` and `linux/arm64` binaries from one machine.

## Goals / Non-Goals

**Goals:**

- One command that takes a fresh server and leaves a working agent on it, verified by a real operation.
- A client path that every later step (`agent install ...`, `agent setup ...`) reuses without changes.
- No management port open on the server, and no unverified server identity.
- The existing `make build`, `make generate` and CI keep working without building the agent for other architectures.

**Non-Goals:**

- Reaching a server through another server (step 4).
- Reading the user's SSH configuration file, using the SSH agent, or password authentication.
- Installing Docker, WireGuard or proxies.
- Non-Linux servers, or Linux servers without systemd.
- Supporting CPU architectures other than amd64 and arm64.
- Signing the agent binary. The SSH connection and the pinned host key are what protect the upload.
- Publishing agent binaries on GitHub Releases, and the release pipeline for them. A later change.
- Downloading the agent binary and uploading it to the server. This flow is planned for the later Android version of `habapm`, after the release pipeline exists.
- End-to-end tests for arm64 and for Ubuntu, and for the other SSH cases: a changed host key, a rejected fingerprint, a missing terminal, a user with and without passwordless `sudo`, and a server without systemd. A later change.

## Decisions

### 1. Command-line application with a command framework

`cmd/habapm` becomes an application with groups of commands. Commands are implemented with a command-line framework (`spf13/cobra`), which is already in the dependency graph through the code generation tools.

```
habapm agent deploy <name> [--addr host:port] [--user user] [--key path] [--agent-bin path]
habapm agent exec <operation> [--allow-version-mismatch]
habapm agent status [--allow-version-mismatch]
habapm agent forget-key <name>
habapm server list
habapm server remove <name>
```

Errors are printed to standard error as one plain line each, without timestamps or stack traces. Command output goes to standard output. The commands write to the streams the framework provides, so tests can capture both.

The root command does not print the usage text when a command fails. Usage is shown only for a wrong command line.

Rationale: grouped commands keep the CLI readable as steps 3 to 5 add `agent install` and `agent setup`. Plain single-line errors suit a tool that a person reads in a terminal and that the GUI will later run as a process.

### 2. Server list as a JSON file

The server list is a JSON file named `config.json` in a `habapm` directory under the user's configuration directory. The directory is the one returned by Go's standard `os.UserConfigDir` function, with no per-system code:

| System | Location |
|---|---|
| Linux | `$XDG_CONFIG_HOME/habapm/config.json`, or `$HOME/.config/habapm/config.json` when `XDG_CONFIG_HOME` is not set |
| macOS | `$HOME/Library/Application Support/habapm/config.json` |
| Windows | `%APPDATA%\habapm\config.json` |

The token is stored in this file in plain text, protected only by the file permission.

The manager code runs on the user's machine, which can be any of the three systems. Only the agent is limited to Linux.

Rationale: a single small file needs no database. The token gives access to the agent, and the agent only runs operations from its catalog, so protecting the file with user permissions is proportionate.

Alternative considered: storing the token in the operating system's keychain. Rejected for now because it needs a different library on each operating system and the GUI is not designed yet.

### 3. Host-key pinning in the server list

The pinned key is stored as an OpenSSH authorized-key line, in the same format as `known_hosts` without the hostname.

On connect:

- If the server has no pinned key, `habapm` fetches the key, shows its SHA256 fingerprint and asks for confirmation. This is skipped when the program is not attached to a terminal, in which case the connection fails with an explanation.
- If the server has a pinned key, `habapm` connects with a callback that compares the presented key with the pinned key and refuses the connection on any difference.

To fetch a key before pinning it, `habapm` makes a first connection with host-key checking turned off. That connection runs no command: it only reads the key. Every connection that runs a command or uploads a file is verified.

Rationale: the SSH library's own `known_hosts` checker reports a changed key and an unknown key differently, but its unknown-key error does not hand back the key that was presented. Collecting the key in a dedicated read-only step keeps the "verify always" rule for every connection that does work.

Alternative considered: using the user's `known_hosts` file. Rejected because the keys would then live in two places and the `habapm` server list would not be self-contained.

### 4. SSH command runner

`internal/infrastructure/sshx` provides:

- `Connect(server, pinnedKey)`: opens a verified connection.
- `Run(ctx, argv, opts)`: runs one command and returns combined output and the exit status.
- `Upload(ctx, content, dest, owner, mode)`: writes a file on the server.

Rules for `Run`:

- Each argument is quoted with `shellescape`-style single-quote escaping before the arguments are joined with spaces, so the remote shell passes them through unchanged.
- Whether privileges are raised is decided for every command, not once per connection. When the SSH user is `root` the command runs directly. Otherwise it is prefixed with `sudo -n --`, which never prompts for a password. A refusal from `sudo` is reported as "root or passwordless sudo access is required".
- A working directory or an environment variable is passed as a prefix (`cd dir &&`, `env K=V`), never through the session's environment facility, because servers refuse it.
- The result reports how the command ended. An exit status of 0 is success. A non-zero exit status is a failure that carries the status and the output. A command terminated by a signal has no exit status and is reported as a failure that names the signal, with the output.

Rationale for checking on every command: `sudo -n` fails immediately when a password is needed, so the check costs one short command. Deciding once per connection would need extra state and could be wrong if `sudo` permission changes during a long deployment.

`Upload` takes the content, its expected size, the destination path, the owner and the permission bits. It streams the content from a reader to the standard input of one remote command. That command writes to a temporary file in the destination directory, checks that the file has exactly the expected size, and only then sets owner and mode and renames it over the destination. If the size differs, or anything else fails, it removes the temporary file and exits with an error.

The size check is what makes a broken content stream a failed upload instead of a truncated file at the destination. A stream that ends early, for example because a compressed agent binary did not decompress completely, still lets the remote command finish writing. Without the check, that command would go on and install the short file.

No SFTP subsystem is needed, and nothing is written to local disk.

Rationale: a failed upload must never replace a working agent binary or token with a partial file. The rename is atomic on the same file system.

### 5. Embedded agent binaries, built by a dedicated make target

The agent is built twice, once per architecture, compressed with gzip and embedded into `habapm`:

```
internal/agentbin/
  gen.go          go:generate directive: go run ./gen
  gen/main.go     generator: exits at once unless HABAPM_BUILD_AGENT is set;
                  otherwise builds the two binaries, compresses them and writes embed_gen.go
  embed_gen.go    embed directives and an accessor by architecture, with each binary's
                  decompressed size (written by the generator)
  dist/           habapa-linux-amd64.gz, habapa-linux-arm64.gz (build output)
```

Running the generator with `HABAPM_BUILD_AGENT` set builds `habapa` for both architectures with `CGO_ENABLED=0`, `-trimpath` and `-ldflags "-s -w"`, compresses each binary with gzip into `dist/`, and writes `embed_gen.go`. Neither the compressed binaries nor the generated file are committed.

`CGO_ENABLED=0` matters because the binary is copied to another machine. It must not depend on a C library being present there.

The binaries are stored compressed to keep `habapm` small. Measured on the current agent code:

| | Raw | gzip |
|---|---|---|
| `habapa` linux/amd64 | 19.3 MB | 7.1 MB |
| `habapa` linux/arm64 | 18.1 MB | 6.4 MB |
| Both | 37.4 MB | 13.5 MB |

gzip was chosen over zstd because gzip is part of the Go standard library, so `habapm` needs no extra dependency to decompress the agent during the upload. zstd would be smaller (11.0 MB for both) but needs a third-party package.

`go generate` runs the generator with the package directory as its working directory, so the generator writes `embed_gen.go` and `dist/` into its current directory. It does not need to know the package path.

The `Makefile` gains one target, `build-habapm`. It sets the environment variable `HABAPM_BUILD_AGENT`, runs the generator and then builds `habapm` into `bin/habapm`. The existing targets do not change:

- `make build` stays `go build ./...`. It does not build the agent for other architectures, so a normal build and CI stay fast.
- `make generate` stays `go generate ./...`. It still reaches the generator's directive, but the generator then exits at once without building anything, because the variable is not set. So `make generate` stays cheap.

The guard lives in the generator program, not in the directive. `go generate` splits a directive on spaces and only understands double quotes, so a shell condition written in the directive would be cut into separate arguments. The directive is only `go run ./gen`, and the first thing the generator does is check the variable.

Reason for generating the embed file rather than writing it by hand: when an `embed` directive names a file that does not exist, the Go tool refuses to build that package. With a hand-written directive, a fresh checkout would fail `go build ./...`, `go vet ./...` and `go test ./...` until the agent binaries were generated, even for work that has nothing to do with the agent. Because the directive lives in a generated file, a fresh checkout has no embed file and everything else builds normally. A placeholder binary committed to git was considered and rejected: a fake agent binary in the repository could be deployed by mistake.

CI gains one step that runs `make build-habapm`, so a change that breaks the embedded build is caught.

At deploy time `habapm` reads the server's CPU architecture with `uname -m` and selects `x86_64` for amd64 and `aarch64` for arm64. The compressed binary is decompressed while it is uploaded: the upload reads from a gzip reader over the embedded data, so the plain binary is never written to disk on the user's machine. The decompressed size of each embedded binary is stored next to it, so the upload can check that the whole binary arrived on the server. The gzip checksum is verified as well when the stream ends, and an error there fails the deployment.

`--agent-bin <path>` uploads the given file instead and skips the architecture check. The override takes an uncompressed binary. A file in gzip format is rejected with an error that says so, because the compressed agent binaries in `dist/` are the files a developer is most likely to pass by mistake.

Rationale: the manager and the agent always come from the same build, so their versions match by construction. The flag keeps development fast.

The step that provides the agent binary for an architecture is the only place that knows where binaries come from. A later change can add a second source there without touching the rest of the deployment.

Alternative considered: making `make build` produce the embedded binaries. Rejected because every build, including CI, would then cross-compile the agent for two architectures.

Alternative considered: embedding the binaries uncompressed. Rejected because it would make every `habapm` build 24 MB larger for no benefit. Decompressing during the upload costs almost nothing.

Alternative considered: having the server download the agent from a public URL. Rejected for now. It fails on servers that cannot reach the download host, which is a realistic case for the servers this tool sets up, and it needs a release pipeline and checksums or signatures.

Planned for later changes, not this one:

- A GitHub release pipeline that publishes the agent binaries.
- A download-then-upload flow, in which the manager downloads the agent and uploads it over SSH. It is intended for the later Android version of `habapm` and depends on the release pipeline, because a downloaded binary must be verified with a checksum or a signature before it is uploaded.

### 6. Deployment steps

The deployment runs these steps in order and stops at the first failure:

1. Add the server to the list if it is new. Connect and verify the host key.
2. Check the server: `uname -s` is `Linux` and `/run/systemd/system` exists.
3. Read the CPU architecture with `uname -m`.
4. Select the agent binary for that architecture: the embedded one, or the file given with `--agent-bin`.
5. Write `/etc/habapa/agent.env` with mode `0600`, owner root. The token is generated on first deployment and reused afterwards.
6. Upload the agent binary to `/usr/local/bin/habapa` with mode `0755`. An embedded binary is decompressed during the upload.
7. Write the systemd unit `/etc/systemd/system/habapa.service`.
8. Run `systemctl daemon-reload`, `systemctl enable habapa`, then `systemctl restart habapa`.
9. Wait for the agent, then run `echo_ok` and check the output.

The environment file `/etc/habapa/agent.env` holds two settings:

```
HABAPA_LISTEN_ADDR=127.0.0.1:7700
HABAPA_API_TOKEN=<token>
```

The listen address is written here rather than in the unit, and `habapm` uses `127.0.0.1`, not `localhost`. The agent accepts any loopback address, so `habapm` must dial exactly the address the agent listens on. `habapm` writes the address itself and keeps `127.0.0.1:7700` as a constant shared by the deployment and the client, so the two cannot disagree. `localhost` is not used because it can resolve to the IPv6 loopback address first, in which case `habapm` and the agent could pick different loopback addresses.

The systemd unit:

```
[Unit]
Description=Haba proxy agent
After=network.target

[Service]
Type=simple
EnvironmentFile=/etc/habapa/agent.env
ExecStart=/usr/local/bin/habapa
Restart=on-failure
RestartSec=2

[Install]
WantedBy=multi-user.target
```

The unit deliberately sets no sandboxing. The agent installs packages and changes network configuration, so it needs the real file system and the ability to gain privileges through the programs it runs.

Rationale: each step produces something the next step depends on, and stopping at the first failure leaves the server in a state that a repeated deployment can continue from.

Interrupting a deployment: when the user presses the interrupt key, the command in progress is cancelled and the deployment stops. It does not move on to the next step. Every step is safe to repeat, and an upload that was interrupted left no file at its destination, so a repeated deployment continues from a consistent state.

### 7. The client transport

`internal/application/agentclient` contains the client generated from `docs/openapi/openapi.yml` with `go tool ogen`, plus a small transport and an operation table.

The transport is an `http.Client` whose `Transport` dials each connection through `ssh.Client.DialContext` to the agent's loopback address. The token is added to every request with the client's security handler. The client sends `habapm`'s version in a request header.

Timeouts are set with the request context, never with the `http.Client` `Timeout` field or transport deadline fields. A connection through an SSH channel cannot honour a deadline, so those settings would make every request fail.

Rationale: the generated client and the token check come from the same document as the agent's server, so the two sides cannot disagree about the contract. Dialing per connection lets HTTP keep-alive reuse a channel.

Version check: before the first request of a command, `habapm` calls the info endpoint and compares the agent's version with its own. A mismatch is an error unless `--allow-version-mismatch` is given. Both binaries are built from the same module and report the same constant, so the check does not need a stored version.

Operation table: `habapm` can only start operations it knows how to call, because each operation has its own typed method in the generated client. A table maps each operation name to a function that calls the matching method. `habapm agent exec` looks the name up in this table before connecting. An unknown name is reported with the list of known names and no request is sent. Adding an operation to the agent therefore means regenerating the client and adding one row to the table.

### 8. Waiting for a job

`habapm agent exec` starts the operation, then polls the job status and reads output from the last offset. New output is printed as it arrives. It ends when the job reaches a final status. On user interrupt, it sends a cancel request and waits a short time for the job to stop.

The deployment's final check uses the same code with `echo_ok` and requires exit code 0 and output `OK`.

Rationale: one code path for every caller. The polling interval starts small and grows to a fixed maximum, so a short job is reported quickly and a long one does not flood the agent.

### 9. Package layout

```
cmd/habapm/main.go                     entry point: build the command tree, run, print errors
internal/application/cli/
  root.go                              command tree, version flag
  agent_deploy.go                      habapm agent deploy
  agent_exec.go                        habapm agent exec
  agent_status.go                      habapm agent status
  agent_forget_key.go                  habapm agent forget-key
  server.go                            habapm server list | remove
internal/application/agentclient/
  .ogen.yml                            client generator configuration
  client.go                            go:generate directive; transport over SSH; version check
  operations.go                        operation table: name to client method
  gen/                                 generated client
internal/application/deploy/
  deploy.go                            deployment steps
  unit.go                              systemd unit text
internal/domain/
  server.go                            server entry model (new)
  inventory.go                         Inventory interface (new)
  errors.go                            sentinel errors (existing file, extended)
internal/infrastructure/sshx/
  connect.go                           verified connections, fingerprint prompt
  run.go                               Run with quoting and sudo
  upload.go                            atomic file upload
internal/infrastructure/inventory/
  file.go                              JSON file inventory
internal/agentbin/
  gen.go                               go:generate directive
  gen/main.go                          generator (guarded), writes embed_gen.go and dist/
  embed_gen.go                         embed directives and accessor (generated)
  dist/                                compressed agent binaries (generated)
tests/e2e/
  compose.yaml                         a fresh VPS in a container: systemd and sshd
  server/Dockerfile                    debian:bookworm-slim with systemd, openssh-server and sudo
  server/entrypoint.sh                 host keys and the test key for root on every start
  e2e_test.go                          build tag, compose lifecycle and helpers
  deploy_test.go                       deployment and the systemd service
  client_test.go                       agent exec, agent status and the token check
Makefile                               build-habapm and test-e2e targets added
.github/workflows/ci.yml               step that runs make build-habapm, and an e2e job
.golangci.yml                          e2e build tag, so the end-to-end tests are linted
.mockery.yml                           manager interfaces added
.gitignore                             embed_gen.go and bin/ entries
```

`internal/domain` already holds the agent's job model, configuration, errors and interfaces from `add-habapa-agent`. The manager-side types are added to the same package, and their mocks are added to the existing `.mockery.yml`.

The generated client is generated into `internal/application/agentclient/gen`. Its files are marked as generated in `.gitattributes`, as the server's generated files are, so that pull request diffs stay readable.

### 10. End-to-end tests

The unit tests use an in-process SSH server and mocks. They cannot show that the agent starts under systemd, that uploaded files have the right owner after `sudo`, or that a request from `habapm` reaches a running agent. The end-to-end tests therefore run the real `habapm` against a real server. Docker Compose provides the server, so that the same environment serves development and CI.

```
tests/e2e/
  compose.yaml          one service, server: systemd as PID 1 and sshd
  server/
    Dockerfile          debian:bookworm-slim with systemd, openssh-server, sudo and iproute2
    entrypoint.sh       prepares a fresh server on every start, then hands over to systemd
  e2e_test.go           build tag, TestMain and the helpers
  deploy_test.go        the deployment and the systemd service
  client_test.go        agent exec, agent status and the token check
```

The `server` service stands in for a fresh VPS.

- systemd runs as PID 1. On a host with cgroup v2 this needs `privileged: true`, a private cgroup namespace, the host's cgroup file system mounted read-write and `tmpfs` mounts for `/run` and `/run/lock`.
- The entry point runs before `sshd`. It generates the host keys that are missing and installs the public key of the test for `root`. The key is passed in the `E2E_SSH_PUBKEY` environment variable.
- `docker compose down` followed by `up` creates a new container with new host keys. That is a rebuilt server. `docker compose restart` keeps the container's file system and its host keys. That is a reboot.
- A health check on the `ssh` service makes `docker compose up --wait` return only when the server accepts connections.

Rules for the tests:

- The package builds only with the tag `e2e`, so `go test ./...` and the normal CI job do not need Docker. The tag is added to the golangci-lint configuration, so the tests are linted as well.
- The tests run `bin/habapm` as a subprocess. `TestMain` fails at once, naming `make build-habapm`, when the binary is missing. The tests do not build it, because that cross-compiles the agent for two architectures.
- Every run gives `habapm` an empty configuration directory. `XDG_CONFIG_HOME`, `HOME` and `APPDATA` point to a temporary directory, so the server list of the user is never touched.
- The private key is generated for each run. No private key is stored in the repository.
- A test that meets the fingerprint prompt runs `habapm` in a pseudo-terminal and types the answer. The pseudo-terminal library is the only dependency the tests add.
- A check on the server runs through `docker compose exec`, not through `habapm`, so the assertions do not depend on the code under test.
- The tests run one after the other against one stack. A helper brings the server to the state a test needs: fresh, or with the agent installed.

The first version has five tests:

1. `TestDeploy_WhenFreshServer_ThenAgentIsInstalledAndWorks`. `habapm` exits with status 0 and prints `OK`. On the server the binary is owned by root with mode `0755`, the environment file is owned by root with mode `0600` and holds the token from the server list, and the unit file has the text from section 6. `systemctl is-enabled` and `systemctl is-active` succeed. The agent listens on `127.0.0.1:7700` and on no other address. Afterwards `agent exec echo_ok` and `agent status` succeed.
2. `TestDeploy_WhenRunAgain_ThenBinaryIsReplacedAndTokenKept`. The binary on the server is replaced by a file that is not the agent. A deployment with no connection flags and no terminal installs the embedded binary again, keeps the token and asks nothing.
3. `TestAgentService_WhenItIsKilled_ThenSystemdRestartsIt`. The agent is killed with `SIGKILL`. `echo_ok` answers again within ten seconds.
4. `TestAgentService_WhenServerReboots_ThenAgentStartsByItself`. `docker compose restart` reboots the server. `echo_ok` answers without a new deployment.
5. `TestAgentCommands_WhenStoredTokenIsWrong_ThenDeployAgainRestoresAccess`. The token in the server list is replaced by another value. `agent exec` reports that the token was not accepted and suggests deploying again. After a deployment, `agent exec echo_ok` prints `OK`.

Rationale: each test checks a requirement of `agent-deploy` or `agent-client` in a way a unit test cannot. Tests 3 and 4 are the only way to check the service settings short of a real machine, because a container restart is a boot for the systemd inside it.

`make test-e2e` runs `build-habapm` and then `go test -tags e2e -count=1 -timeout 15m ./tests/e2e/...`. CI gets a second job, `e2e`, which runs after the build job. It uploads no coverage, because the tests run a binary.

The first task proves that systemd starts in the container, on a developer machine and on the CI runner. If it does not, the fallback is the same image with `sshd` started directly and a stub `systemctl` that records its calls and starts the agent itself. The fallback checks the files and the commands but not systemd's behaviour, and tests 3 and 4 are dropped.

## Risks / Trade-offs

- [Token stored in plain text in the server list] → The file is created with user-only permissions. The token only reaches an agent that runs operations from its catalog. A keychain can replace the file later behind the `Inventory` interface.
- [First connection cannot be verified] → The user confirms the fingerprint out of band. Without a terminal, the connection fails instead of pinning silently.
- [Agent binary is not signed] → It travels over the verified SSH connection. Signing can be added if binaries are ever distributed another way.
- [Agent service runs unsandboxed as root] → Required for installing software. Access is limited to the loopback interface and the token.
- [Quoting bugs in the SSH command runner] → Every argument is quoted by one shared function with table-driven tests for spaces, quotes, `$`, backticks and newlines.
- [Deployment stops half-way] → Every step is safe to repeat. A repeated deployment replaces the binary and the unit and keeps the token.
- [A request through the tunnel hangs] → Every request carries a deadline from its context. The HTTP client's own timeout fields are left unset because they cannot work over an SSH channel.
- [`habapm` cannot start an operation the agent has] → The operation table names every operation `habapm` can start. An operation added to the agent needs a new table row, and this is caught when the client is regenerated.
- [`make generate` rebuilds the agent binaries] → The generator exits at once unless `HABAPM_BUILD_AGENT` is set, and only `make build-habapm` sets it.
- [Version check makes development harder] → `--allow-version-mismatch` turns the check off for a single command.
- [A compressed embedded agent binary does not decompress completely] → The upload checks the written file's size before it replaces the destination, so a short binary is never installed. The gzip checksum is verified as well, and any error fails the deployment.
- [`habapm` is larger than its own code needs] → The two compressed agent binaries add about 13.5 MB. This is the accepted cost of deploying without network access to a download host.
- [systemd does not start in the container] → The first task proves it on a developer machine and on the CI runner. If it fails there, the tests use the same image with `sshd` started directly and a stub `systemctl`, and the two tests of systemd's behaviour are dropped.
- [The end-to-end tests need Docker and take minutes] → They run only with the `e2e` tag and in their own CI job, so `make test` and the normal CI job are unchanged.

## Migration Plan

This change adds a new command. There is nothing to migrate. Rollback is removing the `habapm` binary and the server list file; servers keep a running agent.

## Open Questions

- None.
