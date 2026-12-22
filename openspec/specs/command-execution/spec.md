# command-execution Specification

## Purpose

Defines how the agent runs local programs on behalf of operations, so that every operation gets the same safe, bounded and observable way to execute commands.

## Requirements

### Requirement: Commands are argument lists run without a shell

The agent SHALL run commands as an argument list in a new process, without invoking a shell. The first argument SHALL be the program to run and the remaining arguments SHALL be passed to it unchanged.

#### Scenario: Run a simple command
- **WHEN** an operation runs the argument list `echo`, `OK`
- **THEN** the program `echo` runs with the single argument `OK` and produces the output `OK`

#### Scenario: Shell syntax is not interpreted
- **WHEN** an argument contains shell syntax such as `;`, `|`, `$(...)` or `&&`
- **THEN** the argument is passed to the program unchanged and no shell runs

#### Scenario: Program not found
- **WHEN** the program to run is not installed on the server
- **THEN** the command fails with an error that names the program

### Requirement: Commands have a timeout

Every command SHALL have a timeout. When the timeout expires the agent SHALL stop the command and report the failure as a timeout.

#### Scenario: Command finishes before the timeout
- **WHEN** a command completes before its timeout
- **THEN** the result is reported normally

#### Scenario: Command exceeds the timeout
- **WHEN** a command runs longer than its timeout
- **THEN** the agent stops the command and the result reports a timeout error

### Requirement: Stopping a command stops the whole process tree

When the agent stops a command because of a timeout or a cancellation, it SHALL also stop every process that the command started.

#### Scenario: Child processes are stopped
- **WHEN** a command that started child processes is stopped
- **THEN** the command and all of its child processes are no longer running

### Requirement: Command result

The agent SHALL report for each command its combined standard output and error output, its exit code when the process exited normally, and the error when the command could not run, timed out or was stopped.

#### Scenario: Successful command
- **WHEN** a command exits with status 0
- **THEN** the result reports exit code 0 and the captured output

#### Scenario: Failing command
- **WHEN** a command exits with a non-zero status
- **THEN** the result reports that exit code and the captured output

#### Scenario: Output size is bounded
- **WHEN** a command produces more output than the configured limit
- **THEN** the agent keeps the first part of the output up to the limit, reports that the output was truncated, and the command continues to run

### Requirement: Command environment

The agent SHALL run commands with a minimal environment that includes at least a standard `PATH`, so that commands behave the same regardless of the environment the agent itself was started in.

#### Scenario: Environment is stable
- **WHEN** the agent is started from a shell with an unusual `PATH`
- **THEN** a command run by an operation resolves programs using the standard `PATH` and not the agent's own one
