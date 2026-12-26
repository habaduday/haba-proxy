# Spec Delta

## Purpose

Defines how habapm talks to an agent installed on a server and how it reports the result of the work it asks the agent to do.

## ADDED Requirements

### Requirement: Agent API is reached through the SSH connection

`habapm` SHALL reach a server's agent through the SSH connection to that server. It SHALL NOT connect to the agent's address directly over the network.

#### Scenario: Request through SSH
- **WHEN** `habapm` sends a request to a server's agent
- **THEN** the request travels inside the SSH connection to that server and no separate network connection is made to the agent

### Requirement: Agent requests carry the server's token

`habapm` SHALL send the token stored for the server with every request to that server's agent.

#### Scenario: Authenticated request
- **WHEN** `habapm` sends a request to a server's agent
- **THEN** the request carries that server's token in the `Authorization` header

#### Scenario: Token rejected
- **WHEN** the agent rejects the token
- **THEN** `habapm` reports that the agent did not accept the stored token and suggests deploying the agent again

### Requirement: Agent is identified as compatible

`habapm` SHALL send its own version with every request to an agent and SHALL check the agent's version in the response. It SHALL report an error when the two versions differ, unless the user allows the mismatch.

#### Scenario: Same version
- **WHEN** the agent reports the same version as `habapm`
- **THEN** the request is processed normally

#### Scenario: Different version
- **WHEN** the agent reports a version different from `habapm`'s
- **THEN** `habapm` reports the two versions and suggests deploying the agent again, and does not process the request

#### Scenario: Different version allowed
- **WHEN** the agent reports a different version and the user has allowed the mismatch
- **THEN** `habapm` processes the request

### Requirement: An operation can be started from the command line

The command `habapm agent exec <operation>` SHALL start the named operation on a server's agent, wait until its job finishes and print the job's output. It SHALL report failure when the job fails or is canceled, and show the exit code when there is one.

#### Scenario: Successful operation
- **WHEN** `habapm agent exec echo_ok` is run against a server with a working agent
- **THEN** the command prints `OK` and exits with status 0

#### Scenario: Failing job
- **WHEN** the job finishes with the status `failed`
- **THEN** the command prints the job's output and error and exits with a non-zero status

#### Scenario: Unknown operation
- **WHEN** `habapm agent exec` is run with an operation the agent does not have
- **THEN** `habapm` reports that the agent does not support the operation and exits with a non-zero status

#### Scenario: Operation is interrupted by the user
- **WHEN** the user interrupts the command while the job is running
- **THEN** `habapm` asks the agent to cancel the job, waits briefly for the job to stop and then exits

### Requirement: An operation habapm cannot start is reported without contacting the server

`habapm` SHALL know the operations it can start. When asked to start an operation it does not know, it SHALL report the operation name and the operations it does know, and SHALL NOT send a request to the server.

#### Scenario: Operation name not known to habapm
- **WHEN** `habapm agent exec` is run with an operation name `habapm` does not know
- **THEN** `habapm` reports the name and lists the operations it can start, and no connection is made to the server

### Requirement: Output appears while the job runs

While waiting for a job, `habapm` SHALL read the job's output as it grows and print it, so that the user sees progress without waiting for the job to finish.

#### Scenario: Long-running job
- **WHEN** a job writes output over several seconds
- **THEN** that output is printed while the job is still running, not only after it finishes

### Requirement: Agent status can be shown

The command `habapm agent status` SHALL print the agent's version, the server's hostname, operating system and CPU architecture, and the list of operations the agent supports.

#### Scenario: Show status
- **WHEN** `habapm agent status` is run against a server with a working agent
- **THEN** the agent version, hostname, operating system, CPU architecture and operation names are printed

### Requirement: Agent errors are shown clearly

When the agent answers with an error, `habapm` SHALL print the server's name and the error message from the agent. It SHALL NOT print a stack trace.

#### Scenario: Error response
- **WHEN** the agent answers a request with an error
- **THEN** `habapm` prints the server's name and the agent's error message and exits with a non-zero status

#### Scenario: Agent not reachable
- **WHEN** no agent answers on the server
- **THEN** `habapm` prints the server's name, states that the agent is not reachable and suggests deploying the agent
