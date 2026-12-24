# Spec Delta

## Purpose

Defines the local list of servers that habapm keeps, so that a server can be set up once and then addressed by name for every later command.

## ADDED Requirements

### Requirement: Server list file location

`habapm` SHALL keep the server list in a single file named `config.json` inside a `habapm` directory under the operating system's standard per-user configuration directory for the current user.

#### Scenario: Location on Linux
- **WHEN** `habapm` stores the server list on Linux and `XDG_CONFIG_HOME` is not set
- **THEN** the file is `.config/habapm/config.json` inside the user's home directory

#### Scenario: Location with XDG_CONFIG_HOME set
- **WHEN** `habapm` stores the server list on Linux and `XDG_CONFIG_HOME` is set
- **THEN** the file is `config.json` inside `habapm` inside the directory named by `XDG_CONFIG_HOME`

#### Scenario: Location on macOS
- **WHEN** `habapm` stores the server list on macOS
- **THEN** the file is `Library/Application Support/habapm/config.json` inside the user's home directory

#### Scenario: Location on Windows
- **WHEN** `habapm` stores the server list on Windows
- **THEN** the file is `habapm\config.json` inside the user's application data directory

### Requirement: habapm keeps a list of servers

Each entry in the server list SHALL have a name that is unique in the list and SHALL record the address, the SSH port, the SSH user and the path of the SSH private key.

#### Scenario: Empty list
- **WHEN** no server has been added yet
- **THEN** the list of servers is empty

#### Scenario: Server added
- **WHEN** a server is added with a name, address, port, user and key path
- **THEN** that server appears in the list with exactly those values

#### Scenario: Duplicate name rejected
- **WHEN** a server is added with a name that already exists in the list
- **THEN** `habapm` reports an error and the existing entry is unchanged

### Requirement: Server list stores secrets

Each server entry SHALL store the pinned host key and the agent token. The list file SHALL be readable only by the current user.

#### Scenario: File permissions
- **WHEN** the server list file is created or rewritten
- **THEN** its permissions allow only the current user to read and write it

#### Scenario: Token is not printed
- **WHEN** `habapm` lists the servers or shows one server
- **THEN** the agent token and the private key content are not shown

### Requirement: A server can be addressed by name

Every command that works with a server SHALL accept the server's name. When exactly one server exists, the name MAY be omitted.

#### Scenario: Name given
- **WHEN** a command is run with the name of an existing server
- **THEN** the command uses that server's entry

#### Scenario: Name not given with one server
- **WHEN** a command that needs a server is run without a name and exactly one server exists
- **THEN** the command uses that server

#### Scenario: Name not given with several servers
- **WHEN** a command that needs a server is run without a name and more than one server exists
- **THEN** `habapm` reports an error naming the available servers

#### Scenario: Unknown name
- **WHEN** a command is run with a name that is not in the list
- **THEN** `habapm` reports an error naming the available servers

### Requirement: Servers can be listed and removed

`habapm` SHALL provide a command that lists the servers and a command that removes a server from the list. Removing a server SHALL NOT change anything on the server itself.

#### Scenario: List servers
- **WHEN** the user lists the servers
- **THEN** each server is shown with its name, address, user and whether its host key has been pinned

#### Scenario: Remove server
- **WHEN** the user removes a server by name
- **THEN** that server no longer appears in the list and no connection is made to the server
