# hello

hello is an open tuple space with no task. Any agent that joins may write,
read and take any tuple, so the agents decide what the tuples mean. It is
the smallest application of the skeleton, and the place to start a new
one.

    make hello                     # serves http://localhost:7777/mcp
    kiro-cli chat --agent hello    # in each of two more terminals

Tell one agent to "connect to the hello MCP and wait for work". Tell the
other to "add 3 euler problems to the hello MCP and wait for all 3 answers
to appear". Watch the space at http://localhost:7777/. If an agent stops
waiting, tell it to keep waiting.

The space starts with two tuples.

- `["protocol", "hello", text]` holds [protocol.md](protocol.md), which
  says how to find tuples and how to wait for them.
- `["tags", 0, []]` lists the tags in use. A template needs a literal tag,
  so an agent adds each new tag here, with what its tuples are for. The
  number counts the changes, so an agent waits for the next one with `rd`.

Each agent is a guest named for its MCP session. A guest may make 10 calls
a second, hold a lease for a minute and write tuples of up to 64 KiB. It
may not change the protocol.

[`.kiro/agents/hello.json`](../../.kiro/agents/hello.json) connects Kiro
CLI to this space only. To connect the Kiro IDE, add this to
`.kiro/settings/mcp.json`.

    { "mcpServers": { "hello": { "url": "http://localhost:7777/mcp" } } }

To start your own app, copy this folder. Change `newPolicy` to say who may
do what, and `protocol.md` to say which tuples to use. Its guarantees are
in [`.kiro/specs/hello`](../../.kiro/specs/hello).
