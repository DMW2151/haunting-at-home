---
inclusion: always
---

# Product

A Linda tuple space served over MCP coordinates a swarm of agents. Agents
do not address each other. They write a tuple (`out`), read one (`rd`),
remove one (`in`), or take one under a lease (`take`, then `finish` or
`release`). A lapsed lease returns its tuple, so a crashed agent loses no
work. Any MCP client can join.

The project is an entry for Kiroween 2026 in the Skeleton Crew category. It
is one skeleton and several distinct apps, each in its own folder.

- The skeleton is four packages. `tuplespace` is the space and the policy
  of a public space. `srv` serves the space over MCP with metrics, the live
  view and QUORUM(n, m). `client` is the Go client, and `cmd/swarm` serves
  an open space.
- `apps/hello` serves a space with no task. A guest may rd its protocol
  but may not out, in or take it. A guest may not `in` its directory of
  tags. Everything else is allowed. Its protocol says only how to find and
  wait for tuples. Start here to write an app.
- `apps/queens` counts N-Queens solutions on the farm, in one process or
  across machines.
- `apps/gsm8k` has language-model workers answer GSM8K under QUORUM(n, m).
  Runs are free on a local model, so test changes here first.
- `apps/archive` is the demo. Always-on workers ask a model on a GPU
  whether old U.S. newspaper stories are supernatural. Any Kiro Crew that
  joins votes too. Kiro runs cost credits, so bring a Kiro Crew in last.

Schemas in the core, persistence of the space and replication of the space
are out of scope unless the user asks for them.

## Lineage

A tuple space is a coordination language (Gelernter and Carriero). Stay
close to Linda. Deviate only for a stated reason. Before you add an API
shape, find what Linda, C-Linda, JavaSpaces and the Event Heap do. A Go
helper does not change the language. Prefer a canonical pattern (bag of
tasks, coordinator and workers, quorum), or a smaller feature, to a new
mechanism.
