---
inclusion: fileMatch
fileMatchPattern: ["srv/**/*.go", "client/**/*.go", "cmd/**/*.go"]
---

# Editing the MCP layer

`srv.go` adapts the space to MCP. Its tool argument and result types are
the wire protocol. `client` is a Go client on those types. `cmd/swarm`
serves an open space at /mcp.

- The space is the only validator. Tool schemas describe shape only, so an
  error is the same sentinel in process and on the wire. The server sends
  the text of the error, and `client` restores the sentinel from its
  prefix.
- A decoder must not round an integer before the space sees it.
  `mcp.AddTool` of MCP Go SDK v1.8.0 decodes arguments into a map and
  encodes them again, which rounds integers beyond 2^53. So `srv` registers
  tools with `Server.AddTool` and decodes the raw arguments itself.
- `MaxWait` (2 s) caps one in or take. The SDK sends
  `notifications/cancelled` asynchronously, so a take whose client gave up
  can still claim a tuple for up to `MaxWait`. That tuple returns when its
  lease lapses. Keep the cap short. A client that waits longer calls again,
  as `client` does.
- `MaxReadWait` (30 s) caps one rd, which claims nothing. An agent that
  waits with rd makes fewer identical calls, which agents' loop checks
  flag.
- `wait_ms` 0 checks once. `client.Rdp` and `client.Inp` send it.
- Leases default to `DefaultLease` (1 min) and are capped at `MaxLease`
  (1 h). That cap is the only difference `TestClientIsFaithful` permits.
- Agents send JSON written by hand. Shapes that `client` never sends (no
  `lease_ms`, an unknown field, a fraction) need raw-JSON tests in `srv`,
  as in `srv/srv_test.go`.
- Agents read the instructions of the server and the descriptions of the
  tools and arguments. Keep them true to the behavior.
  `schemaFor` writes the limits into the `wait_ms` and `lease_ms`
  descriptions from the constants.
- Under a policy, each call is the Caller's that `Policy.Admit` names, and
  `tuplespace.Guard` judges it. `whoami` returns the name and Role.

A new or changed tool changes these together: the handler and its argument
and result types in `srv`, the instructions, the `client` method, a case in
`apply` (the steps of `TestClientIsFaithful`), and `.kiro/specs/srv/` and
`.kiro/specs/client/`.

In `cmd/swarm`, request contexts derive from the serve context, so a
shutdown ends waiting calls (`TestServe`). Stop a server you started by its
recorded PID, never with a broad `pkill -f` pattern.
