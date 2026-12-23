# agent-operations Specification

## Purpose

Defines the catalog of operations the agent can perform, so that clients know exactly which work the agent accepts and how to request it.

## Requirements

### Requirement: The agent performs named operations only

The agent SHALL perform only the operations defined in its catalog. It SHALL NOT accept arbitrary commands from clients.

#### Scenario: Requesting an unknown operation
- **WHEN** a client sends a request to start an operation that is not in the catalog
- **THEN** the agent responds with status 404 and no job is created

### Requirement: Each operation has its own start endpoint

The agent SHALL expose one endpoint per operation, accepting the parameters of that operation. An operation without parameters SHALL accept an empty request body.

#### Scenario: Start an operation without parameters
- **WHEN** a client sends a request with an empty body to the start endpoint of an operation that has no parameters
- **THEN** the agent responds with status 202 and a job for that operation

#### Scenario: Malformed start request
- **WHEN** a client sends a request with an invalid body to the start endpoint of an operation
- **THEN** the agent responds with status 422 and no job is created

### Requirement: Operation echo_ok

The agent SHALL provide the operation `echo_ok`, which requires no parameters, declares no locks and runs the command `echo OK`. Its job succeeds with exit code 0 and the output `OK`.

#### Scenario: Run echo_ok
- **WHEN** a client starts the `echo_ok` operation and waits for the job to finish
- **THEN** the job status is `succeeded`, the exit code is 0 and the output is `OK`

#### Scenario: echo_ok is not blocked by other jobs
- **WHEN** a client starts `echo_ok` while another job is running
- **THEN** the `echo_ok` job starts running without waiting for the other job

### Requirement: Operation list is reported by the agent

The agent SHALL report the names of the operations in its catalog on the info endpoint.

#### Scenario: Read the operation catalog
- **WHEN** a client requests the info endpoint
- **THEN** the response contains a list of operation names that includes `echo_ok`
