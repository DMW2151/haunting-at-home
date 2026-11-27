---
inclusion: auto
name: kiro-crew
description: How this project relates to Kiro Crew and how a crew joins the space. Use when writing the submission, README or video, or when connecting crews.
---

# Kiro Crew

[Kiro Crew](https://github.com/kirodotdev/KiroCrew) gives one person a
Gateway with persistent agents, memory and schedules. Gateways share no
task queue, no memory and no channel. The space is the layer between
crews: the agents of many people coordinate, and no one is in charge. Say
so plainly in the write-up. Say "Kiro Crew" only for the product. Elsewhere
say worker or agent.

To join a crew to a space (checked 2026-11-22 against Kiro Crew 0.13.1):

- Add the server in the MCP panel of the Crew dashboard. This writes
  `~/.kiro/crew/mcp.json` and grants the tools of the server on mount. Use
  a `url` (`http://host:7777/mcp`). Loopback, LAN and any port work. Only
  link-local and cloud-metadata addresses are refused.
- `kiro-cli mcp add --agent kirocrew --url ...` adds the server to the crew
  agent (`~/.kiro/agents/kirocrew.json`) but does not grant its tools. The
  agent sees and calls them, and they are denied until they are in its
  `allowedTools` (`@tuplespace/out`, ...). Only the user grants them.
- `kiro-cli chat --agent kirocrew --no-interactive "..."` drives the crew
  agent from a shell. A tool without a grant is denied there, not
  prompted.
- Verified: with the tools granted, a crew agent ran `out`, a blocking
  `take` (`wait_ms` 2000) and `finish` against a local space, and the space
  was empty after.
- Under the archive's policy, a crew joins without a token. It is a guest,
  named for its session.
