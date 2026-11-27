# .kiro

This folder is Kiro's configuration for this repo. It holds rules only. It
keeps no history and no copies of what the code or another file says.

| Path | What it is | When Kiro loads it |
|---|---|---|
| `steering/*.md` | the rules | always, by file match, or by topic (`auto`) |
| `specs/<name>/` | the requirements in EARS form, and the design with its properties traced to tests | with the spec |
| `hooks/*.json` | `make fmt` after each write, and `make check` when the agent stops and before a spec task | at session start |
| `settings/mcp.json` | a local space on port 7777, and the archive at https://haunting.morespinach.xyz/mcp | at startup |

Each package has a spec. The `tuplespace` spec covers the policy, and the
`srv` spec covers `cmd/swarm`. `client` has its own spec. QUORUM
(`srv/quorum.go`) has a spec, and so does each app that needs one.

Each property in a design names its test in backticks. Keep the names true
when a test is renamed.
