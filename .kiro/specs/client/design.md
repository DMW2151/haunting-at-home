# Design Document

## Overview

`client.Space` has the methods of `tuplespace.Space`, each with a context.
It also has `Who` and `Close`. It implements `tuplespace.Interface`, so a
worker or a protocol in `srv` runs on it unchanged.

## Architecture

    client.Space ── MCP over streamable HTTP ──▶ srv ──▶ tuplespace.Space

Each method is one tool call, except a blocking call, which calls again
until a match is found or its deadline is near. All clients in a process
share one `http.Client` with a timeout, so they share its connections.

## Components and Interfaces

- `Dial(ctx, url)` and `DialAs(ctx, url, token)` open a session.
  `DialWait(ctx, url, wait)` retries the dial until the server is up or
  wait ends.
- `Out`, `Rd`, `In`, `Rdp`, `Inp`, `Take`, `Renew`, `Finish` and `Release`
  behave as they do on `tuplespace.Space`. `Rdp` and `Inp` are rd and in
  with wait_ms 0.
- `Who(ctx) (name, role, error)` calls whoami.
- `Close()` ends the session.

## Data Models

The client uses the wire types of `srv`, which
`.kiro/specs/srv/design.md` describes. It keeps no state but its session.

## Correctness Properties

### Property 1: The MCP_Client is faithful

The test draws sequences of operations, favoring values that are hard to
carry over the wire. For each sequence, an MCP_Client gives the same
results as an in-process Space. It returns the same Tuples and the same
class of error. Its Lease expiries are within ttl of the call, capped at
MaxLease. The served Space ends holding the same Tuples in the same order.
Test: `TestClientIsFaithful` (property).

**Validates: Requirements 1.1, 1.4**

### Property 2: Blocking is bounded

A blocking call with no match returns context.DeadlineExceeded within its
deadline. A call without a deadline keeps waiting past one MaxWait, in one
bounded call after another, until a match is written. Tests:
`TestClientIsFaithful` (property, under deadlines) and
`TestClientWaitsPastMaxWait`.

**Validates: Requirements 1.2, 1.3**

### Property 3: Edge cases

A lease duration that is not a whole number of milliseconds rounds up. A
reply that claims a match without a Tuple is an error, not a panic. Many
clients in one process reuse their connections. Tests: `TestLeaseRounding`,
`TestMalformedReply` and `TestConnectionReuse`.

**Validates: Requirements 1.5, 1.6, 1.7**

### Property 4: Tokens and names

A client dialed with a granted Token acts as its Name and Role, and Who
reports them. A Guest gets the name of its session. Test: `TestPolicyOverMCP`.

**Validates: Requirements 2.1, 2.2**

## Error Handling

- A tool error whose text starts with the text of a sentinel becomes an
  error that wraps that sentinel. Other tool errors stay plain errors.
- A blocking call returns context.DeadlineExceeded when its deadline leaves
  no time to wait again.

## Testing Strategy

- `TestClientIsFaithful` is a differential test. It applies the same
  random steps to a space in process and to a served space over MCP, and
  requires the same outcome from each step. Then it compares the two spaces
  in memory. `make full` runs it 3,000 times.
- The tests of `srv` that need a client over MCP live here, so that `srv`
  does not import `client`. `.kiro/specs/srv/` lists them.
- `BenchmarkThroughput` measures performance.
