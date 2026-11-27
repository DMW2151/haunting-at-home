# .kiro

This folder is Kiro's configuration for this repo. It holds rules only, and
no history.

| Path | What it is |
|---|---|
| `steering/*.md` | the rules, loaded always, by file match or by topic |
| `specs/<name>/` | requirements in EARS form, and a design whose properties name their tests |
| `hooks/*.json` | `make fmt` after each write, and `make check` when the agent stops and before a spec task |
| `agents/hello.json` | a Kiro CLI agent for the hello space on localhost:7777 |
| `settings/mcp.json` | the live archive at https://haunting.morespinach.xyz/mcp |

Each package, QUORUM and each app has a spec. When a test is renamed, rename
it in the spec too.
