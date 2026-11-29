# Design Document

## Overview

`srv.go` is a thin adapter that exposes a Space as MCP tools, with no
coordination logic. Its argument and result types are the wire protocol.
The Space is the only validator. With a Policy, `srv` names the Caller of each
request and sends the call through a `tuplespace.Guard`. The viewer and the
metrics both observe the Space. `cmd/swarm` serves an open Space with all
of these.

## Architecture

    cmd/swarm ──▶ srv ──▶ tuplespace
    client ─────▶ srv ──▶ tuplespace

    MCP client ── Authorization ──▶ srv: Policy.Admit names the Caller
                                     │
                                     ▼
                                   Guard ──▶ Space ◀── viewer (redacts), metrics

A call arrives as an MCP tool call over streamable HTTP. The MCP_Server
decodes the arguments from the bytes that the client sent. It calls the
Space, or the Guard under a Policy, with a wait capped at MaxReadWait for
rd and at MaxWait otherwise. It returns the result both as structured
content and as text. A blocking call that finds nothing within its wait
returns found false, and the caller calls again to wait longer.

## Components and Interfaces

`srv.New(*tuplespace.Space, *tuplespace.Policy) *mcp.Server` registers these
tools. The Policy is nil for an open Space.

| Tool | Arguments | Result | Space operation |
|---|---|---|---|
| out | `OutInput` | `Empty` | Out |
| rd, in | `MatchInput` | `MatchOutput` | Rd, In |
| take | `TakeInput` | `TakeOutput` | Take |
| renew | `RenewInput` | `RenewOutput` | Renew |
| finish, release | `LeaseInput` | `Empty` | Finish, Release |
| whoami | `Empty` | `WhoOutput` | none; it reports the Caller |

- `srv.Handler(space, policy)` serves /mcp, the Viewer at /, /changes and
  /metrics. `srv.Serve` and `srv.Start` serve the handler on a listener.
- The Caller of a call comes from its `Authorization` header. Without one,
  the Caller is a Guest named for its session. `ErrForbidden` and
  `ErrRateLimited` travel as tool errors, as the sentinels of the Space do.
- `metrics` is unexported. Each served Space has one, in a Prometheus
  registry of its own. It observes the Space and records each Call that
  `srv` reports. /metrics serves it together with
  `prometheus.DefaultGatherer`. The default gatherer holds QUORUM's
  counters, the Go runtime's metrics and the collectors that an app adds
  with `prometheus.MustRegister`. QUORUM's counters are unexported in
  `srv`, so `srv_test.go` exports them to the external tests.
- `schemaFor` appends the limits that `limits` builds to the descriptions
  of `wait_ms` and `lease_ms`. `limits` takes MaxWait or MaxReadWait,
  DefaultLease and MaxLease from the constants, because struct tags cannot
  refer to them.
- A Session of a client that died stays open until it has been idle for 30
  minutes, because an agent can think for minutes between calls. So the
  clients that matter for a demo are the active ones, which called in the
  last minute.
- `cmd/swarm [-addr host:port]` serves until SIGINT or SIGTERM, and sweeps
  each second.
- On shutdown, `Serve` lets replies that are being written finish. Then it
  closes the other connections. net/http counts a connection that has sent
  no request as busy for five seconds, so a spare client connection or a
  TCP probe would otherwise hold the shutdown open.

## Data Models

- These are the wire types: `OutInput{tuple}`, `MatchInput{template, wait_ms}`,
  `MatchOutput{found, tuple}`, `TakeInput{template, wait_ms, lease_ms}`,
  `TakeOutput{found, lease_id, tuple, expires}`,
  `RenewInput{lease_id, lease_ms}`, `RenewOutput{expires}`,
  `LeaseInput{lease_id}`, `WhoOutput{name, role}`, and `Empty`. `Empty`
  is the result of out, finish and release, and the arguments of whoami.
- These are the Metrics:

      swarm_sessions                                   gauge
      swarm_clients_active{role}                       gauge
      swarm_calls_total{tool, role, outcome}           counter
      swarm_call_seconds{tool}                         histogram
      swarm_changes_total{op}                          counter
      swarm_tuples{state="stored"|"leased", tag}       gauge
      swarm_quorum_*                                   counters, one per count

  Roles and outcomes are few. There are as many tags as the protocols of
  the Space use, and for a public Space a Policy limits them. Caller names
  are not labels, because there can be one for each Guest. The observer
  runs under the lock of the Space, so it only updates Prometheus metrics,
  which are safe for concurrent use. A label must be valid UTF-8, and a tag
  always is, because Out normalizes it through JSON.

## Correctness Properties

### Property 1: Each tool is its Space operation

For each sequence of operations, a client over MCP gets the same result as
an in-process Space. Lease expiries are capped at MaxLease. A Space error
arrives as a tool error with the text of the error. Test:
`TestClientIsFaithful` (property, in `client`). `.kiro/specs/client/`
describes it.

**Validates: Requirements 1.1, 1.3, 1.5, 1.6**

### Property 2: Limits and argument checks

An in or take that asks to wait longer than MaxWait waits at most MaxWait.
A rd may wait past MaxWait, up to MaxReadWait. A rd claims nothing, so a
longer wait costs nothing, and an agent that waits by calling rd again makes
fewer identical calls, which agents' loop checks flag. The test checks
that a rd may wait past MaxWait. No test waits the full MaxReadWait. take
and renew without lease_ms lease for DefaultLease. Arguments with an
unknown field, or of the wrong type, are tool errors. Only hand-written
calls send these shapes, so the tests send raw JSON over in-memory
transports. The descriptions of `wait_ms` and `lease_ms` that a client
reads state the limit that bounds them. Tests: `TestWaitCapped`,
`TestDefaultLease`, `TestBadArguments` and `TestLimitsDescribed`.

**Validates: Requirements 1.2, 1.4, 1.7, 1.8**

### Property 3: Callers over MCP

A Guest is named for its session and cannot `in`. A granted Token gets its
Name and Role. An unknown Token is denied. whoami reports the Caller. With
no Policy, the Space is open. Test: `TestPolicyOverMCP` (in `client`).

**Validates: Requirements 2.1, 2.2, 2.3, 2.4, 2.5**

### Property 4: The viewer shows changes, redacted

/changes returns the Changes after any number, in order. The view of a
Guest shows only the tag of a Tuple that the guest Role may not rd. A
viewer with a Token whose Role may rd it sees it whole. Tests:
`TestChanges` and `TestRedaction`.

**Validates: Requirements 3.1, 3.2**

### Property 5: Calls, Sessions and Changes are counted and served

Over MCP, the connected Sessions are counted. Each Call is counted by tool,
Role and outcome, including a forbidden Call under a Policy. Each Change is
counted by operation, and the stored and leased Tuples show in their
gauge, by tag. /metrics serves these as Prometheus text, together with the
counts of the default registry. Test: `TestMetricsOverMCP` (in `client`).

**Validates: Requirements 4.1, 4.2, 4.3, 4.4, 4.6, 5.1**

### Property 6: The counts of QUORUM follow its decisions

In each run of the decision property, the counts change by what the run
did. They grow by the tasks set, the votes counted and the tasks sent to
tiebreakers. They count each task's decision by how the restated rule made
it. Test: `TestDecisionsFollowRules` (property, under `rapid.SyncTest`).

**Validates: Requirements 4.5**

### Property 7: The command serves and stops cleanly

The Swarm_Command serves a Space at /mcp and sweeps it each second. When
its context is done, it shuts down cleanly while a client is connected and
a call waits for a match. It also shuts down promptly while a connection
that has sent nothing is open. Only a caller blocked before a Lease expires
can see the sweep, which wakes the caller before its wait ends. Tests:
`TestServe`, `TestServeSilentConn` and `TestServeSweeps`.

**Validates: Requirements 6.1, 6.2, 6.3, 6.4**

### Property 8: What a client is told

A client learns what each tool does to the space before it calls it. rd
and whoami only read. in and finish can discard a tuple for good, so they
are destructive. out, take, renew and release keep every tuple, so they
are not. Every tool acts on the space alone, so none is open-world. The
server advertises only tools. Its tools never change, and it sends no log
messages. /mcp refuses a request whose Origin names another site.
Clients outside browsers send no Origin. Tests: `TestAdvertised` and
`TestCrossOrigin`.

**Validates: Requirements 1.9, 1.10, 1.11**

## Error Handling

- A Space or Guard error becomes a tool error whose text is the text of the
  error. `client` restores the sentinel from that prefix. Only a result
  that does not encode is a protocol error.

## Testing Strategy

- The properties above cover each requirement.
- Tests that need a client over MCP are in `client`, so that `srv` does not
  import `client`, except for QUORUM's foreign worker test.
- `BenchmarkThroughput` in `client` measures operations a second over MCP.
  HTTP and JSON set the rate. `steering/performance.md` has the numbers.
