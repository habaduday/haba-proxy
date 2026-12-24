# Spec Delta

## Purpose

Defines how habapm connects to servers over SSH, makes sure it is talking to the right server, and runs commands and uploads files there.

## ADDED Requirements

### Requirement: Connections use explicit settings

`habapm` SHALL connect with the address, port, user and private key stored for the server. It SHALL NOT use the user's SSH configuration file, the SSH agent or keys found automatically on the machine.

#### Scenario: Connect with stored settings
- **WHEN** `habapm` connects to a server
- **THEN** it connects to the stored address and port and authenticates as the stored user with the stored private key

#### Scenario: Key file missing
- **WHEN** the private key file stored for a server does not exist
- **THEN** `habapm` reports an error naming the key file and makes no connection attempt

### Requirement: Server identity is verified on every connection

`habapm` SHALL verify the server's host key on every connection. It SHALL compare the key presented by the server with the key pinned for that server.

#### Scenario: Pinned key matches
- **WHEN** the server presents the same key that is pinned for it
- **THEN** the connection continues

#### Scenario: Key has changed
- **WHEN** the server presents a key different from the one pinned for it
- **THEN** `habapm` refuses to connect, reports that the server's key has changed, and does not run any command on the server

#### Scenario: Server key not yet pinned
- **WHEN** `habapm` connects to a server for the first time
- **THEN** it shows the key's fingerprint and asks the user to confirm it before continuing

#### Scenario: User rejects the fingerprint
- **WHEN** the user does not confirm the shown fingerprint
- **THEN** `habapm` stops, pins nothing and runs no command on the server

#### Scenario: Fingerprint confirmed
- **WHEN** the user confirms the shown fingerprint
- **THEN** `habapm` stores the key as pinned for that server and continues

### Requirement: Pinned key can be replaced

`habapm` SHALL provide a way to forget the pinned key of a server, for the case where the server was rebuilt and its key legitimately changed. After that, the next connection asks for confirmation again.

#### Scenario: Forget pinned key
- **WHEN** the user forgets the pinned key of a server and then connects to it
- **THEN** `habapm` shows the server's current fingerprint and asks for confirmation again

### Requirement: Commands run as argument lists

`habapm` SHALL run commands on the server as an argument list, with the first argument as the program and the rest as its arguments. It SHALL quote every argument so that the remote shell passes it unchanged. It SHALL NOT interpret shell syntax in arguments.

#### Scenario: Arguments arrive unchanged
- **WHEN** a command is run with arguments that contain spaces, quotes or shell operators
- **THEN** the program on the server receives each argument exactly as given

#### Scenario: Command succeeds
- **WHEN** a command exits with status 0 on the server
- **THEN** `habapm` returns its output and no error

#### Scenario: Command fails
- **WHEN** a command exits with a non-zero status on the server
- **THEN** `habapm` returns an error that contains the exit status and the command's output

#### Scenario: Command is ended by a signal
- **WHEN** a command is terminated by a signal on the server and has no exit status
- **THEN** `habapm` returns an error that names the signal and contains the command's output

#### Scenario: Connection cannot be established
- **WHEN** the SSH connection to the server cannot be established
- **THEN** `habapm` reports an error naming the server and runs no command

### Requirement: Commands run with root privileges when needed

`habapm` SHALL run commands on the server as root. When the configured SSH user is not root, `habapm` SHALL raise privileges with `sudo` without prompting for a password, and SHALL report a clear error when that is not allowed.

#### Scenario: Connected as root
- **WHEN** the SSH user is root
- **THEN** commands run directly

#### Scenario: Connected as a user with passwordless sudo
- **WHEN** the SSH user is not root and is allowed to run commands with `sudo` without a password
- **THEN** commands run with root privileges through `sudo`

#### Scenario: sudo needs a password
- **WHEN** the SSH user is not root and `sudo` asks for a password
- **THEN** `habapm` reports that the user needs root or passwordless `sudo` access and runs no further command

### Requirement: Files can be uploaded

`habapm` SHALL upload a file to the server with a given destination path, owner, group and permission bits. The upload SHALL not leave a partially written file at the destination if it fails.

#### Scenario: Upload a file
- **WHEN** a file is uploaded to a destination path
- **THEN** the file exists on the server with the uploaded content, the requested owner and the requested permission bits

#### Scenario: Upload fails
- **WHEN** an upload fails part-way
- **THEN** no file is created or replaced at the destination path
