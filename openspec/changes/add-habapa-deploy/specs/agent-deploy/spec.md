# Spec Delta

## Purpose

Defines how habapm installs and upgrades the agent on a server, and how it makes sure the installed agent is working before reporting success.

## ADDED Requirements

### Requirement: Deploy installs the agent on a server

The command `habapm agent deploy` SHALL install the agent on a server over SSH. When given a name that is not in the server list, it SHALL add the server to the list first, using the connection settings given on the command line.

#### Scenario: Deploy to a new server
- **WHEN** `habapm agent deploy` is run with a name, address, user and key path that are not in the server list
- **THEN** the server is added to the list and the agent is installed on it

#### Scenario: Deploy to a known server
- **WHEN** `habapm agent deploy` is run with the name of a server already in the list
- **THEN** the stored connection settings are used and the agent is installed or upgraded on that server

### Requirement: Server is checked before installation

Before installing, `habapm` SHALL check that the server runs Linux with systemd. It SHALL refuse to install on a server that does not.

#### Scenario: Supported server
- **WHEN** the server runs Linux and systemd is running as the service manager
- **THEN** the deployment continues

#### Scenario: Unsupported server
- **WHEN** the server does not run Linux or does not use systemd
- **THEN** `habapm` reports that the server is not supported and installs nothing

### Requirement: Matching agent binary is installed

`habapm` SHALL install an agent binary built for the server's CPU architecture. It SHALL provide binaries for amd64 and arm64.

#### Scenario: amd64 server
- **WHEN** the server's CPU architecture is amd64
- **THEN** the agent binary installed on the server is the amd64 build

#### Scenario: arm64 server
- **WHEN** the server's CPU architecture is arm64
- **THEN** the agent binary installed on the server is the arm64 build

#### Scenario: Unsupported architecture
- **WHEN** the server's CPU architecture is neither amd64 nor arm64
- **THEN** `habapm` reports that the architecture is not supported and installs nothing

#### Scenario: Custom agent binary
- **WHEN** `habapm agent deploy` is run with a path to an agent binary
- **THEN** that binary is installed instead of the embedded one and no architecture check is made

#### Scenario: Custom agent binary is compressed
- **WHEN** `habapm agent deploy` is run with a path to a file in gzip format
- **THEN** `habapm` reports that the custom agent binary must be an uncompressed binary and installs nothing

### Requirement: Agent runs as a systemd service

`habapm` SHALL install the agent as a systemd service that runs as root, is started at boot, is restarted when it exits with an error and is started at the end of the deployment.

#### Scenario: Service after deployment
- **WHEN** the deployment has finished
- **THEN** the agent service is running and enabled to start at boot

#### Scenario: Service restarts after a failure
- **WHEN** the agent process exits with an error
- **THEN** systemd starts it again

### Requirement: Agent receives a token

`habapm` SHALL generate a random token for a server on its first deployment and SHALL pass it to the agent on that server in a file readable only by root. It SHALL store the token with the server entry.

#### Scenario: First deployment
- **WHEN** a server is deployed for the first time
- **THEN** a token is generated, stored with the server entry and written on the server in a file that only root can read

#### Scenario: Token file permissions
- **WHEN** the agent's environment file has been written on the server
- **THEN** its permission bits allow only root to read and write it

### Requirement: Deployment is safe to repeat

Running `habapm agent deploy` again on a server SHALL upgrade the agent in place. It SHALL keep the server's existing token and SHALL replace the agent binary and the service definition.

#### Scenario: Upgrade
- **WHEN** `habapm agent deploy` is run on a server that already has the agent
- **THEN** the agent binary and service definition are replaced, the token is unchanged and the agent is running afterwards

### Requirement: Agent works before success is reported

At the end of a deployment `habapm` SHALL wait until the agent answers on the server, start the `echo_ok` operation and wait for its job to finish. It SHALL report success only when that job succeeds with the output `OK`.

#### Scenario: Agent answers
- **WHEN** the installed agent answers and the `echo_ok` job succeeds with the output `OK`
- **THEN** `habapm` reports that the deployment succeeded and shows the output

#### Scenario: Agent does not answer
- **WHEN** the agent does not answer within a waiting period
- **THEN** `habapm` reports that the agent did not start and the deployment as failed

#### Scenario: Check job fails
- **WHEN** the `echo_ok` job fails or does not produce the output `OK`
- **THEN** `habapm` reports the deployment as failed and shows the job's output
