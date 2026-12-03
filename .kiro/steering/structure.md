---
inclusion: always
---

# Structure

- `tuplespace/` is the core. It is a Linda space with leases, and it has no
  MCP and no I/O.
  - `tuplespace.go` is the space. Its package doc lists the guarantees.
  - `policy.go` is the policy of a served space, after Law-Governed Linda. A
    `Policy` holds Roles, written in Go, and the grants of tokens. A Role has
    limits and an ordered list of Clauses, read as the arms of a match
    expression. `Policy.Admit` names the Caller of a request. A `Guard`
    checks each call of that Caller against its Role. The space itself has
    no guard.
- `srv/` is the server.
  - `srv.go` offers the space as MCP tools and has `Serve`. The tool
    argument and result types are the wire protocol. With a Policy, it names
    the Caller of each call and guards the space.
  - `quorum.go` is QUORUM(n, m), the protocol the server offers. n distinct
    workers answer each task, m more break ties, and the coordinator decides
    by vote. `Quorum.Run` is the coordinator and `Quorum.Work` is a worker.
    `Farm()` is QUORUM(1, 0), which is the bag of tasks.
  - `metrics.go` serves /metrics from Prometheus's default registry. It has
    the counts of the space and QUORUM's counters, and an app adds its own.
  - `viewer.go` and `index.html` serve /, a live view of the changes of the
    space and the jobs of QUORUM. Under a policy, the view shows only what
    the viewer can read.
- `client/` is a Go client for a served space, on the types of `srv`.
  Agents and other languages use any MCP client.
- `cmd/swarm/` serves an open space at /mcp.
- `apps/<app>/` holds one app each, with a spec in `.kiro/specs/<app>/`.
  - `hello` is one `main`. It serves a space with no task. The space starts
    with `protocol.md`, which says only how to find and wait for tuples, and
    an empty directory of tags. Its one Role, guest, may rd the protocol
    but may not out, in or take it. A guest may not `in` the directory.
    Everything else is allowed. `.kiro/agents/hello.json` is a Kiro CLI
    agent in it.
  - `queens` counts N-Queens solutions on the farm. `deploy/` measures how it
    scales on two droplets.
  - `gsm8k` runs GSM8K under QUORUM(n, m) with Ollama workers and grades
    each answer by its final number. `deploy/` runs it on DigitalOcean GPU
    nodes.
  - `archive` reads NewsWire (1878–1977), each year in chunks.
    QUORUM(2, 1) decides each story. One binary runs as the space and
    coordinator (`-serve`), as a worker (`-join`) or as the storage shim
    (`-store`). `policy.go` has two Roles. A guest works only under its own
    name, and the coordinator may do anything. `protocol.md` tells an agent
    how to join. `deploy/` is one DOKS cluster with CPU and GPU nodes,
    Prometheus, Grafana and Traefik.
- `.kiro/` is described in `.kiro/README.md`.

Dependencies point inward. `cmd` and `client` import `srv`. `srv`
imports `tuplespace`. `apps` import all three. `Quorum` takes a
`tuplespace.Interface`. Both `*tuplespace.Space` and `*client.Space`
implement it, so a coordinator or a worker runs either in the process of
the space or over MCP.
