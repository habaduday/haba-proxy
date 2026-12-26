# HABA-proxy roadmap

This file is the map of the project: where it stands, where it is going, and why
things are the way they are. It is not a specification. Behavior is specified in
`openspec/specs/` and in the OpenSpec changes under `openspec/changes/`. When this
file and a change disagree, the change wins and this file should be corrected.

Update this file when a change is planned or archived, or when a decision in it
changes.

## 1. What is being built

HABA-proxy installs and runs a proxy chain for its user:

```
local service -> first server -> optional second server -> internet
```

The command-line tool comes first. A graphical interface is added later on top of
the same core.

| Program | Runs on | Role |
|---|---|---|
| `habapm` ("proxy manager") | The user's machine: Linux, macOS, Windows | Keeps the list of servers, connects to them over SSH, installs the agent, asks agents to run operations, and later runs the local end of the chain |
| `habapa` ("proxy agent") | Each server: Linux with systemd, amd64 or arm64 | Runs as a root service, offers an HTTP API on the loopback interface, and performs a fixed catalog of operations as background jobs |
| Android version of `habapm` | Android | Planned for later. Same role as `habapm`, with a different way of delivering the agent binary |

Command surface the project is aiming at:

```
habapm agent deploy  <server>    install or upgrade habapa on a server
habapm agent install docker      install Docker on a server
habapm agent install wireguard   install WireGuard on a server
habapm agent setup   site2site   set up a link between two servers
habapm agent setup   dumbproxy   set up the dumbproxy proxy
habapm client start              run the local end of the chain
```

Only the first of these is planned in detail so far. The original request used
`habapm install agent`. It became `habapm agent deploy` so that it cannot be
confused with `habapm agent install <component>`.

## 2. High-level design

### 2.1 Management path and data path

```
   your machine                 server 1                      server 2 (optional)
 +------------------+         +---------------------+       +---------------------+
 | local service    |         |                     |       |                     |
 |  habapm client   |- data ->| proxy / tunnel      |--???-->| exit                |
 |                  |         |                     |       |                     |
 |  habapm CLI/GUI  |= ssh ==>| habapa (root)       |       | habapa (root)       |
 +--------+---------+         +---------------------+       +----------^----------+
          |                                                            |
          +========= ssh (direct, or through server 1) ===============+
```

The two paths are independent.

- **Management path (decided).** `habapm` connects to each server over SSH with
  settings it stores itself. `habapa` listens on `127.0.0.1:7700` only, and `habapm`
  reaches that address through the SSH connection. No management port is open on
  the server. Every API request carries a per-server token. `habapm` runs plain
  SSH commands only to install or upgrade the agent; everything else goes through
  the agent's named operations.
- **Data path (not designed yet).** The diagram shows one guess: a proxy such as
  dumbproxy on the first server and a tunnel such as WireGuard between the two
  servers. Which component runs where, and what the local client connects to, has
  not been decided. See section 5.

### 2.2 Agent API, as implemented

| Method and path | Token | Purpose |
|---|---|---|
| `GET /ping` | No | The process is up |
| `GET /info` | Yes | Agent version, hostname, operating system, CPU architecture, operation names |
| `POST /operations/echo_ok` | Yes | Start `echo_ok`, which runs `echo OK`. Answers 202 with the job |
| `GET /jobs/{id}` | Yes | The job's record |
| `GET /jobs/{id}/output?offset=N` | Yes | Output written since byte offset N |
| `POST /jobs/{id}/cancel` | Yes | Cancel a queued or running job. 409 for a finished job |

- A job moves from `queued` to `running` and ends as `succeeded`, `failed` or
  `canceled`.
- Each operation declares the locks it needs. Jobs that share a lock run one at a
  time, in start order. `echo_ok` declares none, so it never waits.
- Jobs live in memory and are lost when the agent restarts. Finished jobs are kept
  for one hour.
- Errors are JSON: `{"error": "..."}`. Status codes: 401 bad token, 404 unknown
  resource, 409 conflicting request, 422 invalid input.
- The contract is `docs/openapi/openapi.yml`. The agent's server is generated from
  it with ogen. `habapm`'s client will be generated from the same file.

Agent configuration, read from the environment:

| Variable | Default | Meaning |
|---|---|---|
| `HABAPA_LISTEN_ADDR` | `127.0.0.1:7700` | Listen address. Must be a loopback address |
| `HABAPA_API_TOKEN` | None, mandatory | The API token. The agent refuses to start without it |
| `HABAPA_JOB_RETENTION` | `1h` | How long finished jobs are kept |
| `HABAPA_JOB_MAX` | `1000` | Maximum number of jobs kept |
| `HABAPA_OUTPUT_LIMIT` | `1048576` | Maximum captured output per job, in bytes |

Files on a server after deployment (planned in step 2):

| Path | Mode | Content |
|---|---|---|
| `/usr/local/bin/habapa` | `0755` | The agent binary |
| `/etc/habapa/agent.env` | `0600`, root | Listen address and token |
| `/etc/systemd/system/habapa.service` | | Starts the agent at boot, restarts it on failure |

### 2.3 Decisions

| Area | Decision | Reason |
|---|---|---|
| Topology | Each agent acts only on its own server. `habapm` coordinates work that spans servers | No server holds credentials for another server. Relaying through an agent can be added later without changing the API |
| Transport | Agent API on the loopback interface, reached through SSH, with a bearer token. HTTPS maybe later | No management port on a proxy server and no certificates to manage. SSH is needed for installation anyway |
| API model | Only named operations. Every operation is a background job | A leaked token can only start operations that were written on purpose. A job survives a dropped connection, which matters because operations may change the network they are reached over |
| Health check | `echo_ok` is the end-to-end check. `/ping` only says the process is up | A finished `echo_ok` job with the output `OK` proves authentication, job handling and command execution together |
| Job scheduling | Operations declare locks. Jobs sharing a lock never overlap | Two package installations must not run at once, but a health check must not wait behind one |
| Commands | Argument lists, never shell strings | Removes quoting and injection problems, locally and over SSH |
| Names | `habapm` and `habapa` | Requested names: proxy manager and proxy agent |
| Deploy command | `habapm agent deploy` | Distinguishes installing the agent from installing a component through the agent |
| SSH access | Explicit connection settings only. No `~/.ssh/config`, no SSH agent, no passwords. Step 2b plans to ask for a password once, to install `habapm`'s key on a fresh server; the password is not kept | Predictable and self-contained. Reaching a server through another server is planned for step 4 |
| Server identity | The server's key is confirmed once by the user and then pinned. A changed key is refused | Prevents connecting to the wrong machine after a rebuild or an attack |
| Server key | One key pair for all servers, generated and kept by `habapm` (step 2b). `--key` selects another key | The public key can be chosen in a provider's panel before the server exists, and a key per server would only add finer revocation |
| Privileges | Commands run as root. `sudo` without a password when the SSH user is not root | Installing software needs root |
| Agent delivery | Embedded in `habapm`, gzip-compressed. `--agent-bin` overrides | Works when neither side can reach a download host. Manager and agent versions match by construction. Needs no release pipeline |
| Server list | `<user config dir>/habapm/config.json`. Token in plain text, file readable by the user only | One small file, no database |
| Platforms | Agent: Linux with systemd, amd64 and arm64, Debian and Ubuntu first. Manager: Linux, macOS, Windows | |
| Version check | `habapm` refuses an agent of a different version unless told not to | Both come from the same build. Avoids hard-to-diagnose mismatches |
| Code | go-lib as the SDK, the example-site layout, OpenAPI first with ogen | Requested at the start of the project |

The server list location comes from Go's `os.UserConfigDir`, with no per-system
code:

| System | Location |
|---|---|
| Linux | `$XDG_CONFIG_HOME/habapm/config.json`, or `~/.config/habapm/config.json` |
| macOS | `~/Library/Application Support/habapm/config.json` |
| Windows | `%APPDATA%\habapm\config.json` |

### 2.4 Facts worth knowing

These were found while planning. They explain several of the decisions above.

**go-lib (v1.3.3)**

- Its HTTP server fixes the response write timeout at 15 seconds and can listen
  on a TCP address only. Neither is configurable. This is why operations are
  background jobs that clients poll.
- Its defaults listen on all interfaces and start a metrics server on port 8081.
  The agent builds its own go-lib configuration instead of loading go-lib's.
- Its configuration loader fills every zero-valued field from the environment
  defaults. A value set in code on an embedded configuration does not survive
  loading.
- Its request log does not record headers, so the token cannot leak into logs.

**SSH (`golang.org/x/crypto/ssh`)**

- A connection opened through an SSH channel has no deadline support. Setting one
  always fails. Timeouts must come from the request context.
- An SSH command is one string that the remote shell parses. Every argument has
  to be quoted.
- Servers usually refuse to set environment variables for a command. Debian and
  Ubuntu accept only `LANG` and `LC_*`. Pass variables as an `env K=V` prefix.
- A remote command can be ended by a signal. Then there is no exit status.
- It reports an unknown host key and a changed host key as different errors, but
  its unknown-key error does not hand back the key that was presented.
- It offers `password` and `keyboard-interactive` authentication as two separate
  methods. A server can allow only one of them, so a client has to try both.

**ogen**

- With a bearer security scheme in the document, ogen generates a security
  handler and calls it before every operation. A failed check is passed to the
  handler's `NewError`, which must map it to 401.
- The generated client has one typed method per operation. There is no call by
  name, so `habapm` keeps a table from operation names to client methods.

**Go toolchain**

- `go generate` splits a directive on spaces and understands only double quotes.
  Shell logic in a directive is cut into separate arguments. Put conditions inside
  the generator program.
- A generator run by `go generate` starts with the package directory as its
  working directory.
- An `embed` directive that names a missing file stops its package from building.
  The agent binaries and their embed file are therefore generated together.

**systemd**

- `NoNewPrivileges=yes` stops a service and its children from gaining privileges
  through the programs they run. `ProtectSystem=strict` makes the file system
  read-only. Both would break an agent that installs software, so the agent's unit
  sets neither.

**The agent and the servers**

- The agent accepts only loopback listen addresses. `habapm` writes
  `HABAPA_LISTEN_ADDR=127.0.0.1:7700` into the agent's environment file and dials
  the same constant. `localhost` is not used because it may resolve to the IPv6
  loopback first.
- A deployment uploads the agent as a stream. The server checks the size of what
  it received before replacing the old binary, so a broken stream cannot install a
  truncated agent.
- The agent binary is 19.3 MB for amd64 and 18.1 MB for arm64. With gzip it is
  7.1 MB and 6.4 MB, so both architectures add 13.5 MB to `habapm`.
- The stock `debian:bookworm-slim` and `ubuntu:24.04` images have neither `curl`
  nor `wget`.

**dumbproxy** (SenseUnit/dumbproxy, from its README at the time of writing)

- It has no authentication by default and listens on all interfaces on port 8080.
  Any setup must always set an authentication method.
- It refuses connections to private and loopback destinations by default, so proxy
  users cannot reach the agent's port through it.

## 3. Roadmap

| Step | Change | Status | Delivers | Needs |
|---|---|---|---|---|
| 1 | `add-habapa-agent` | Done, archived 2026-12-22 | The `habapa` binary: API, background jobs, `echo_ok` | |
| 2 | `add-habapa-deploy` | Planned, pull request #4 open | `habapm agent deploy`, `agent exec`, `agent status`, SSH access, server list | Step 1 |
| 2b | SSH bootstrap (working name `add-ssh-bootstrap`) | Not planned | A key pair kept by `habapm`, and a password asked for once to install it on a fresh server | Step 2 |
| 3 | Agent recipes (working name `add-agent-recipes`) | Not planned | `habapm agent install docker` and `habapm agent install wireguard` | Step 2 |
| 4 | Agent setups (working name `add-agent-setups`) | Not planned | `habapm agent setup site2site` and `habapm agent setup dumbproxy` | Step 3 and the data path design |
| 5 | Local client (working name `add-habapm-client`) | Not planned | `habapm client start` | Step 4 |
| 6 | GUI | Not planned | A graphical interface on the same core | Steps 2 to 5 |
| A | Release pipeline | Not planned | Agent binaries published on GitHub Releases | Step 2 |
| B | Android version of `habapm` | Not planned | `habapm` on Android, using download-then-upload | Step A and step 2 |

Each step is one OpenSpec change: plan it (proposal, specs, design, tasks),
implement it on a branch named after the change, merge it through a pull request
into `main`, then archive it.

### Step 1: the agent (done)

What it delivered is described in sections 2.2 and 2.3. Its four capabilities are
now the project's main specs: `agent-api`, `agent-jobs`, `agent-operations` and
`command-execution`.

### Step 2: deploying the agent (planned)

Scope of `add-habapa-deploy`:

- `habapm agent deploy <name>` installs or upgrades the agent on a server over
  SSH. A new server is given with `--addr`, `--user` and `--key`. Running it again
  upgrades in place and keeps the token.
- `habapm agent exec <operation>` starts an operation, prints its output as it
  grows and exits with the job's result.
- `habapm agent status` shows the agent's version, hostname, operating system,
  CPU architecture and operations.
- `habapm agent forget-key <name>`, `habapm server list` and
  `habapm server remove <name>` manage the server list.
- The agent binaries are embedded in `habapm`. `make build-habapm` builds them
  for both architectures, compresses them and builds `habapm`. `make build` and
  `make generate` are unchanged.
- An end-to-end test environment in `tests/e2e/`: a server with systemd and
  `sshd` in Docker Compose, and tests that run `habapm` against it. The other
  SSH cases and other distributions are left to a later change.

A deployment runs nine steps and stops at the first failure: add the server,
check for Linux and systemd, read the CPU architecture, choose the binary, write
the agent's environment file, upload the binary, write the systemd unit, reload,
enable and restart the service, then wait for the agent and run `echo_ok`.

It is done when, on a fresh server, `habapm agent deploy` ends with `echo_ok`
printing `OK`.

### Step 2b: SSH bootstrap

Goal: start from a fresh VPS for which the user has no key yet.

Step 2 needs a key file that the server already accepts. A fresh VPS often comes
with only a root password, or with no password at all and a panel where a public
key is chosen when the server is created. This step closes that gap:

```
 fresh VPS with a root password       provider panel, no password given
             |                                         |
             v                                         v
 habapm agent deploy web1             a command that prints the public key
   --addr <ip>, no --key                      (name not decided)
             |                                         |  paste it when the VPS is created
             v                                         |
 asks for the password (*)                             |
 installs the public key                               |
             |                                         |
             +--------------------+--------------------+
                                  v
                        connects with the key     <- where step 2 takes over
                                  |
                                  v
                   the deployment steps of step 2

 (*) after the fingerprint has been confirmed
```

Decisions:

- **One key for all servers.** `habapm` generates it the first time it needs it
  and keeps it in its own configuration directory, next to `config.json`. A
  server entry records the path of that key when no `--key` is given. `--key`
  still selects a key of the user's own.
- **The password is asked for when there is no usable key.** With no `--key`,
  `habapm` connects with its own key. If that key does not exist yet, or the
  server does not accept it, `habapm` asks for the password and installs the
  public key. With `--key`, a key the server does not accept is an error and
  nothing is asked.
- **The password is typed in the terminal and is not kept.** It is not a
  command-line flag and is not written anywhere. It is used once, to install the
  public key.
- **Passwordless `sudo` is still required.** The SSH user must be `root` or be
  allowed to run `sudo` without a password. The password is never used for
  `sudo`. This is a known limitation.

What follows from these and from step 2:

- The fingerprint is confirmed before the password is asked for, so the password
  is only sent to a server whose key has been confirmed.
- Without a terminal nothing can be asked, so the deployment fails there, as it
  does for the fingerprint in step 2. The GUI (step 6) will need a dialog for
  the password.
- Success is reported only after `habapm` has connected again with the key.

It will probably include:

- A command that prints the public key, for users who choose the key in the
  provider's panel when the VPS is created.
- An `ed25519` key pair.

To decide before planning:

- The name of the command that prints the public key, and whether `habapm`
  prints the public key when it generates the key.
- Whether a later step should disable password login once the key works. It can
  lock the user out, so this step leaves the `sshd` configuration alone.

### Step 3: agent recipes

Goal: make a server ready to carry traffic by installing software through the
agent.

It will probably include:

- New agent operations for installing Docker and WireGuard. Each one is a catalog
  entry, an API endpoint, a row in `habapm`'s operation table and a lock, so that
  two installations never overlap.
- A command group `habapm agent install <component>` with flags per component.
- More information about the server on the info endpoint, such as the
  distribution and its release, because recipes depend on it.

To decide before planning:

- Where Docker comes from: the distribution's packages, Docker's own repository,
  or static binaries. Where WireGuard comes from, and whether the kernel module
  or the userspace implementation is used.
- Which distributions and releases to support.
- Whether the agent's default output limit of 1,048,576 bytes is enough for
  installation logs.

### Step 4: agent setups

Goal: configure the chain between the servers.

It will probably include:

- Operations that configure dumbproxy and a server-to-server WireGuard tunnel.
- Coordination across servers in `habapm`: running jobs on several servers in a
  chosen order and passing results between them, for example public keys.
- Reaching a server through another server when the user's machine cannot reach
  it directly.

To decide before planning:

- The data path: which component runs on which server and what it connects to.
- Where WireGuard keys are generated. Private keys should not leave their server,
  so `habapm` would collect only public keys.

### Step 5: the local client

Goal: run the local end of the chain on the user's machine with
`habapm client start`.

To decide before planning:

- What the client connects to on the first server. Candidates: a proxy port on
  the server, an SSH dynamic port forward, or a WireGuard tunnel from the user's
  device. The choice decides what steps 3 and 4 must set up on the servers, so it
  should be made before step 4 is planned.
- Whether the client runs in the foreground or as a background service.

### Step 6: the GUI

Goal: the same core with a graphical interface. It will need its own dialog for
confirming a server's key, because there is no terminal to ask in, a dialog for
the password of step 2b, and a safer place for tokens than a plain file.

### Later: release pipeline and Android

- **Release pipeline.** Publish agent binaries on GitHub Releases, with checksums
  or signatures. It is needed before any component downloads the agent.
- **Android version of `habapm`.** It downloads the agent binary and uploads it
  over SSH, instead of carrying it inside. It depends on the release pipeline.

## 4. Ideas parked for later

None of these is planned. They are kept here so they are not lost.

- **Job results.** A job carries only output and an exit code today. Exchanging
  WireGuard public keys between servers will need a structured result.
- **A list of jobs.** An endpoint that lists recent jobs, so a client can find a
  job again after losing its identifier.
- **Keeping jobs across restarts.** The job store is behind an interface, so a
  file or database implementation can be added.
- **HTTPS for the agent API.** The token is already part of the API, so only the
  listener and certificates would change.
- **A Unix socket instead of a TCP port.** It would rely on file permissions
  rather than the token, and would work where SSH port forwarding is disabled.
- **Passing the expected server key on the command line**, for scripts that
  cannot answer the fingerprint question.
- **Keeping tokens in the operating system's keychain.**
- **More commands:** uninstall the agent, show the agent's log, change a server's
  connection settings.
- **A smaller agent binary.** Most of its size comes from dependencies of go-lib
  that the agent does not use.
- **More CPU architectures and distributions** than amd64, arm64, Debian and
  Ubuntu.
- **Signing agent binaries** when the release pipeline exists.
- **Stopping a job without waiting for it** when the user interrupts a command.
  Today the job is cancelled.
- **Checking Windows antivirus tools** against a `habapm` build that contains the
  embedded agent binaries. Not tested yet.
- **More end-to-end tests.** A changed host key after a rebuild, a rejected
  fingerprint, no terminal, a user with and without passwordless `sudo`, a
  server without systemd, Ubuntu and arm64. They extend the end-to-end
  environment of step 2.

Two things to keep in mind for steps 3 and 4:

- **Network access from servers.** Installing packages needs the server to reach a
  package repository. A server with restricted access may not. The same problem
  is why the agent binary is embedded rather than downloaded. One way out is the
  download-then-upload flow planned for Android: `habapm` downloads and uploads.
- **Servers without a download tool.** A setup that needs to fetch something on
  the server cannot assume `curl` or `wget` is installed.

## 5. Open questions

These need an answer before the next changes are planned.

1. **Data path.** What does the local client connect to on the first server: a
   proxy port, an SSH tunnel or a WireGuard tunnel? Where does dumbproxy run, on
   the first server only or on both?
2. **"site2site".** Does it mean a WireGuard tunnel between the two servers?
3. **Role of Docker.** Is it needed only to run the proxy in a container, or for
   more? If the proxy can run as a plain binary, Docker might be optional.
4. **Reachability.** Can the user's machine reach the second server directly, or
   only through the first one?
5. **Servers.** Which distributions and releases, besides Debian and Ubuntu, must
   be supported?
6. **GUI.** Which technology, and which platforms?
7. **Releases.** When should the first release be cut, and how are versions
   numbered?

## 6. How the project got here

1. **Exploration.** The references were read: go-lib and the example-site
   project used as the layout model. The topology, the transport, the API model
   and the program names were agreed on.
2. **`add-habapa-agent`** was planned with a proposal, four specs, a design and
   tasks. It was implemented, archived on 2026-12-22 and merged through pull
   requests 1 to 3.
3. **`add-habapa-deploy`** was planned, then reviewed against the finished agent
   code. The review corrected eleven points in the plan, among them: timeouts
   over SSH must use the request context, `habapm` needs a table from operation
   names to client methods, and the agent's listen address is written by `habapm`.
4. The server list location was settled on the standard per-user configuration
   directory.
5. **Agent delivery** was discussed: embedding against downloading on the server.
   Embedding with gzip was chosen. The release pipeline and the Android
   download-then-upload flow were moved to later changes.
6. The `add-habapa-deploy` branch was pushed and pull request 4 was opened.
7. This roadmap was added.
8. **Step 2b** was added after the goal of an easy start with a fresh VPS came
   up. Step 2 needs a key that the server already accepts, so a password asked
   for once and a key pair kept by `habapm` were decided on. Both stay out of
   `add-habapa-deploy`, which is large enough already.
