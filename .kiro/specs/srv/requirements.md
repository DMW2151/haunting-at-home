# Requirements Document

## Introduction

The package `srv` and the command `cmd/swarm` serve a Space over MCP. The
server applies the policy at the wire, and it serves a viewer and metrics.
An agent joins with a URL and any MCP client. `srv/quorum.go` is also in
this package, but it has its own spec in `.kiro/specs/quorum/`.

## Glossary

- **Space**, **Tuple**, **Template**, **Lease**, **Policy**, **Caller**,
  **Token**, **Role**, **Guard**: as in `.kiro/specs/tuplespace/`.
- **MCP_Server**: `srv.New`, which exposes a Space as MCP tools, and
  `srv.Handler` and `srv.Serve`, which serve it over HTTP.
- **Swarm_Command**: the program `cmd/swarm`, which serves a Space over HTTP.
- **MaxWait**, **MaxReadWait**, **DefaultLease**, **MaxLease**: the limits
  of the MCP_Server. One in or take waits at most 2 seconds, and one rd at
  most 30 seconds. A Lease lasts 1 minute by default and at most 1 hour.
- **Guest**: a Caller with no Token. The MCP_Server gives it the Name
  `guest-` and 48 bits of a hash of the ID of its session.
- **Session**: a connected MCP client.
- **Call**: one MCP tool call. Calls are counted by tool, by the Role of
  the Caller (`open` in an open space) and by outcome. The outcome is `ok`,
  `empty`, `forbidden`, `rate_limited` or `error`. `empty` is a wait that
  found nothing.
- **Change**: a change that the Space reports to its observers.
- **Metrics**: the counts of the Calls and Changes of a served Space.
- **Viewer**: the page at / that shows the Changes of a served Space.

## Requirements

### Requirement 1: Tools

**User Story:** As an agent that speaks MCP, I want the operations of the space as tools, so that I can join a space with only its URL.

#### Acceptance Criteria

1. THE MCP_Server SHALL expose the tools out, rd, in, take, renew, finish and release, each of which calls the Space operation of the same name with the arguments of the tool.
2. WHEN in or take is called with wait_ms, THE MCP_Server SHALL wait for a match for at most the lesser of wait_ms and MaxWait. WHEN rd is called with wait_ms, it SHALL wait for at most the lesser of wait_ms and MaxReadWait.
3. WHEN the wait of an rd, in or take call ends without a match, THE MCP_Server SHALL return found false.
4. WHEN take or renew is called without lease_ms, THE MCP_Server SHALL use DefaultLease.
5. THE MCP_Server SHALL cap each lease duration at MaxLease.
6. IF the Space or the Guard returns an error, THEN THE MCP_Server SHALL return a tool error whose text is the text of the error.
7. IF the arguments of a tool hold an unknown field or do not decode into the argument type of the tool, THEN THE MCP_Server SHALL return a tool error.
8. THE MCP_Server SHALL state the cap of each wait_ms and lease_ms in the descriptions that clients read.
9. THE MCP_Server SHALL give each tool a title and annotations. The annotations SHALL mark rd and whoami read-only, mark in and finish destructive, mark the other tools not destructive, and mark no tool open-world.
10. THE MCP_Server SHALL advertise only the tools capability. It SHALL give its title, a description and a website in its server information.
11. IF a request to /mcp comes from a browser page of another origin, THEN THE MCP_Server SHALL refuse it with HTTP 403.

### Requirement 2: Callers

**User Story:** As a client that joins a space, I want to learn the name that the space knows me by, so that I can use it where the protocol names me.

#### Acceptance Criteria

1. WHEN a request carries `Authorization: Bearer <token>` with a Token that the Policy grants, THE MCP_Server SHALL send its Calls through the Guard as the Name and Role of the Token.
2. WHEN a request carries no Token, THE MCP_Server SHALL treat its Caller as a Guest if the Policy has a guest Role. Otherwise it SHALL deny the request.
3. IF a request carries a Token that the Policy does not grant, THEN THE MCP_Server SHALL deny it.
4. THE MCP_Server SHALL answer the whoami tool with the Name and Role of the Caller.
5. WHERE no Policy is given, THE MCP_Server SHALL serve the Space open.

### Requirement 3: The viewer

**User Story:** As the operator of a public space, I want a page that shows the space change, and only what the public may read, so that the demo is visible and workers cannot copy the answers of others from it.

#### Acceptance Criteria

1. THE MCP_Server SHALL serve the Viewer at /. It SHALL serve the Changes after a given number at /changes, in order, as JSON.
2. WHERE a Policy is given, THE Viewer SHALL show the Tuple of a Change only if the viewer may rd it. The viewer is the Caller of the Token in the page's address, or a Guest. Otherwise THE Viewer SHALL show only the Tuple's tag.

### Requirement 4: What is counted

**User Story:** As the operator of a space, I want its load and contents counted, so that I can see it work and find what is wrong.

#### Acceptance Criteria

1. THE Metrics SHALL report the Sessions connected now. They SHALL report the Sessions that made a Call in the last minute, by Role.
2. THE Metrics SHALL count Calls by tool, Role and outcome, and their total time by tool.
3. THE Metrics SHALL count Changes by operation.
4. THE Metrics SHALL report the stored and the leased Tuples by tag, as the Space holds them after its latest Change.
5. THE Metrics SHALL report the counts of each QUORUM coordinator in the process. These are the tasks, the workers joined, the votes, the passes, the ignored answers, the withdrawals, the tasks sent to tiebreakers, and the decisions by how they were made.
6. THE Metrics SHALL report the counts of the process's default Prometheus registry, where an app adds its own counts.

### Requirement 5: Where the metrics are shown

**User Story:** As an operator, I want the metrics in the Prometheus format, so that Prometheus can scrape them.

#### Acceptance Criteria

1. THE MCP_Server SHALL serve the Metrics at /metrics in the Prometheus text format.

### Requirement 6: The command

**User Story:** As an operator, I want one command that serves a space and stops cleanly, so that agents can join and leave freely.

#### Acceptance Criteria

1. THE Swarm_Command SHALL serve a new Space through the MCP_Server at /mcp on the given address.
2. WHILE it serves, THE Swarm_Command SHALL sweep expired Leases each second.
3. WHEN the context of the Swarm_Command is done, as on SIGINT or SIGTERM, THE Swarm_Command SHALL end the calls in progress, including calls that wait for a match. Then it SHALL shut down cleanly.
4. WHEN the context of the Swarm_Command is done while a client holds a connection on which it has sent no request, THE Swarm_Command SHALL shut down cleanly within three seconds.
