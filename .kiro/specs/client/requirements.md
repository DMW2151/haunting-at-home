# Requirements Document

## Introduction

The package `client` is a Go client for a Space served by `srv`. It must
behave exactly as an in-process Space does, so that a worker runs against
either one unchanged.

## Glossary

- **Space**, **Tuple**, **Template**, **Lease**, **Token**: as in
  `.kiro/specs/tuplespace/`.
- **MCP_Server**, **MaxWait**, **MaxLease**: as in `.kiro/specs/srv/`.
- **MCP_Client**: `client.Space`, made by `client.Dial` or `client.DialAs`.

## Requirements

### Requirement 1: Faithful to the Space

**User Story:** As a Go program, I want a remote space that behaves exactly like an in-process one, so that a worker runs against either unchanged.

#### Acceptance Criteria

1. THE MCP_Client SHALL give the same result as an in-process Space for each operation and argument, including Rdp and Inp. The one exception is that the MCP_Server caps lease durations at MaxLease.
2. WHILE a blocking call finds no match and the deadline of its context is more than one second away, THE MCP_Client SHALL keep waiting in calls of at most MaxWait each.
3. WHEN the deadline of the context of a blocking call is one second away or less, THE MCP_Client SHALL check for a match once and return context.DeadlineExceeded if it finds none.
4. WHEN the MCP_Server reports a Space or Guard error, THE MCP_Client SHALL return an error that matches the same sentinel under errors.Is.
5. WHEN a lease duration is not a whole number of milliseconds, THE MCP_Client SHALL round it up to the next millisecond.
6. IF a reply reports a match but carries no Tuple or no Lease ID, THEN THE MCP_Client SHALL return an error.
7. WHILE many MCP_Clients in one process call one MCP_Server at once, THE MCP_Client SHALL reuse TCP connections. It SHALL open about two for each client, however many calls it makes.

### Requirement 2: Callers

**User Story:** As a worker on a governed space, I want to dial with a token and learn my name, so that I can act as my role and name myself where the protocol asks.

#### Acceptance Criteria

1. WHEN DialAs is given a Token, THE MCP_Client SHALL send it as `Authorization: Bearer <token>` with each request.
2. WHEN Who is called, THE MCP_Client SHALL return the Name and Role that the MCP_Server knows the caller by.
