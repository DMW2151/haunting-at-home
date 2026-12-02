# .kiro

This folder is Kiro's configuration for Haunting@Home, a Kiroween 2026
Skeleton Crew entry. It holds rules only, and no history.

| Path | What it is |
|---|---|
| `steering/*.md` | the rules, loaded always, by file match or by topic |
| `specs/<name>/` | requirements in EARS form, and a design whose properties name their tests |
| `hooks/*.json` | `make fmt` after each write, and `make check` when the agent stops and before a spec task |
| `agents/hello.json` | a Kiro CLI agent for the hello space on localhost:7777 |
| `settings/mcp.json` | the live archive at https://haunting.morespinach.xyz/mcp |


## Steering

| File | Loads | What it holds |
|---|---|---|
| `product.md` | always | what the skeleton and each app is |
| `structure.md` | always | the packages, the apps and their dependencies |
| `tech.md` | always | Go style, dependencies and commands |
| `testing.md` | always | the model, the properties and the test conventions |
| `workflow.md` | always | spec-first change, hooks, and the checks |
| `apps.md` | `apps/**` | the layout of an app, its tests and its deploy folder |
| `tuplespace-core.md` | `tuplespace/**/*.go` | the core's guarantees |
| `wire.md` | `srv`, `client`, `cmd` | the MCP wire format |
| `performance.md` | on topic | how to benchmark and what to trust |
| `kiro-crew.md` | on topic | how a Kiro Crew joins a space |

## Specs

| Spec | For |
|---|---|
| `tuplespace` | the space, matching, leases and the policy |
| `srv` | the MCP tools, metrics and the live view |
| `client` | the Go client over MCP |
| `quorum` | QUORUM(n, m), the coordinator and the workers |
| `hello` | the open space |
| `queens` | the N-Queens farm |
| `gsm8k` | the math eval by vote |
| `archive` | the live demo |

A change to a guarantee starts with the requirement, then the property,
then the model, then the code. When a test is renamed, rename it in the
spec too.

## Hooks

| Hook | Event | Runs |
|---|---|---|
| `format` | after a write | `make fmt` |
| `stop-check` | when the agent stops | `make check`; a failure sends the agent back to fix it |
| `task-check` | before a spec task | `make check`; a failure stops the task |

## Agents

`agents/hello.json` gives Kiro CLI one MCP server, the hello space, and
only that server's tools. It is the agent used in the hello demo.
