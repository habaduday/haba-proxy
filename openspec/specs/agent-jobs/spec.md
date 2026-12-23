# agent-jobs Specification

## Purpose

Defines how the agent runs work as background jobs, and how a client follows and controls that work, so that long operations survive connection drops and report their progress and result.

## Requirements

### Requirement: Starting an operation creates a job

The agent SHALL create a job for every started operation and SHALL respond immediately with the job's identifier and its current status.

#### Scenario: Start returns job identifier
- **WHEN** a client starts an operation
- **THEN** the agent responds with status 202, a job identifier and the job status `queued`

### Requirement: Job lifecycle

A job SHALL move through the status `queued`, then `running`, and finish in exactly one of `succeeded`, `failed` or `canceled`. A finished job SHALL not change status afterwards.

#### Scenario: Successful job
- **WHEN** a job's operation completes without error
- **THEN** the job status becomes `succeeded`

#### Scenario: Failing job
- **WHEN** a job's operation returns an error
- **THEN** the job status becomes `failed`

#### Scenario: Canceled job
- **WHEN** a running job is canceled and its operation stops as requested
- **THEN** the job status becomes `canceled`

#### Scenario: Unknown job
- **WHEN** a client requests the status of a job identifier the agent does not know
- **THEN** the agent responds with status 404

### Requirement: Job record

The agent SHALL expose for each job its identifier, the name of the operation, the status, the time it was created, the time it started running, the time it finished, an exit code when one applies, and an error message when the job failed.

#### Scenario: Finished job record
- **WHEN** a client requests the status of a job that has finished
- **THEN** the response contains the operation name, the final status, the creation, start and finish times, and an exit code or an error message as applicable

#### Scenario: Queued job record
- **WHEN** a client requests the status of a job that has not started
- **THEN** the response contains the status `queued` and no start time, finish time, exit code or error message

### Requirement: Job output can be read incrementally

The agent SHALL capture the standard output and standard error produced by a job and SHALL return them on request from a client-supplied byte offset.

#### Scenario: Read output from the beginning
- **WHEN** a client requests the output of a job without an offset
- **THEN** the agent responds with status 200, the captured output starting at byte 0 and the offset of the end of the returned data

#### Scenario: Read new output only
- **WHEN** a client requests the output of a job with the offset returned by an earlier request
- **THEN** the agent responds with only the output captured after that offset

#### Scenario: Offset beyond the end of output
- **WHEN** a client requests the output of a job with an offset larger than the size of the captured output
- **THEN** the agent responds with status 422 and no output

### Requirement: Job can be canceled

The agent SHALL accept a cancel request for a job that is queued or running and SHALL reject it for a finished job.

#### Scenario: Cancel a running job
- **WHEN** a client requests cancellation of a running job
- **THEN** the agent responds with status 202, the job's operation is stopped and the job status becomes `canceled`

#### Scenario: Cancel a queued job
- **WHEN** a client requests cancellation of a queued job
- **THEN** the agent responds with status 202 and the job status becomes `canceled` without the operation being run

#### Scenario: Cancel a finished job
- **WHEN** a client requests cancellation of a job that has finished
- **THEN** the agent responds with status 409 and the job status is unchanged

### Requirement: Jobs with conflicting locks run one at a time

Each operation SHALL declare a set of locks. The agent SHALL NOT run two jobs that share a lock at the same time, and SHALL run jobs that share no lock concurrently.

#### Scenario: Conflicting jobs are serialized
- **WHEN** a job holding lock A is running and another job requiring lock A is started
- **THEN** the second job stays `queued` until the first job finishes and only then starts running

#### Scenario: Non-conflicting jobs run concurrently
- **WHEN** a job requiring lock A is running and a job requiring no lock is started
- **THEN** the second job starts running without waiting

### Requirement: Job retention

The agent SHALL keep finished jobs for a retention period and SHALL then discard them. The agent MAY discard a finished job earlier when a configurable maximum number of jobs is exceeded, discarding the oldest finished jobs first.

#### Scenario: Finished job expires
- **WHEN** a finished job has been kept for longer than the retention period
- **THEN** a status request for that job returns 404

#### Scenario: Queued and running jobs are not discarded
- **WHEN** the maximum number of jobs is exceeded
- **THEN** no queued or running job is discarded

### Requirement: Agent configuration

The agent SHALL take its listen address, API token, job retention period and maximum number of jobs from environment variables, with the listen address defaulting to the loopback interface. The API token SHALL have no default value.

#### Scenario: Defaults
- **WHEN** the agent is started with only the API token set
- **THEN** it listens on the loopback interface and uses the default retention period and maximum number of jobs

#### Scenario: Overrides
- **WHEN** the listen address, retention period or maximum number of jobs is set in the environment
- **THEN** the agent uses the provided values
