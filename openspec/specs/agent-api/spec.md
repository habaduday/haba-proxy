# agent-api Specification

## Purpose

Defines how a client reaches the agent service and is authenticated, so that only callers with the secret token can ask the agent to do work.

## Requirements

### Requirement: Agent listens on the loopback interface only

The agent SHALL accept API connections only on the loopback interface of its server.

#### Scenario: Loopback client can reach the API
- **WHEN** a client connects to the agent address from the same server
- **THEN** the request is processed

#### Scenario: Remote client cannot reach the API
- **WHEN** a client on another machine sends a request to the agent address
- **THEN** no connection to the agent is established

### Requirement: Agent refuses to start without a token

The agent SHALL refuse to start when no API token is configured.

#### Scenario: Missing token
- **WHEN** the agent is started without an API token
- **THEN** it exits with an error before accepting any connection

#### Scenario: Token configured
- **WHEN** the agent is started with an API token
- **THEN** it starts and accepts connections

### Requirement: Requests must carry the token

The agent SHALL accept an API request only when it carries the configured token in the `Authorization` header as a bearer token, compared in constant time.

#### Scenario: Valid token
- **WHEN** a request carries the configured token
- **THEN** the request is processed

#### Scenario: Missing token
- **WHEN** a request carries no `Authorization` header
- **THEN** the agent responds with status 401 and does not perform the requested work

#### Scenario: Wrong token
- **WHEN** a request carries a token different from the configured one
- **THEN** the agent responds with status 401 and does not perform the requested work

#### Scenario: Unknown route with valid token
- **WHEN** an authenticated request targets a route that does not exist
- **THEN** the agent responds with status 404

### Requirement: Public endpoints

The agent SHALL serve a health check and an info endpoint. The health check SHALL be reachable without the token. The info endpoint SHALL require the token and report the agent version, the server hostname, the operating system and the CPU architecture.

#### Scenario: Health check without token
- **WHEN** a client requests the health check endpoint
- **THEN** the agent responds with status 200 and a body indicating the service is available

#### Scenario: Info with token
- **WHEN** a request with a valid token targets the info endpoint
- **THEN** the agent responds with status 200 and the agent version, hostname, operating system and CPU architecture

### Requirement: Error responses use a common format

The agent SHALL return every error response as a JSON object with an `error` field containing a short message, and SHALL not include internal details such as stack traces or file paths.

#### Scenario: Unauthorized request body
- **WHEN** the agent responds with status 401
- **THEN** the response body is a JSON object whose `error` field is a short message

#### Scenario: Internal failure
- **WHEN** processing a valid request fails unexpectedly
- **THEN** the agent responds with status 500 and a JSON object whose `error` field is a generic message without internal details
