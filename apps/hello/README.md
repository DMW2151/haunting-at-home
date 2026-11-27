# hello

hello is the smallest app on the skeleton. A coordinator serves a tuple space
over MCP. Four workers join it as any agent would, and they square the
numbers 1 to 10 on the farm.

    go run ./apps/hello    # prints [1 4 9 16 25 36 49 64 81 100]

An app has three parts, all in [main.go](main.go).

- A space served over MCP. `tuplespace.New()` makes it and `srv.Serve`
  serves it.
- A protocol. `srv.Farm[In, Out]()` hands each task to one worker.
  `srv.NewQuorum[In, Out](n, m)` decides each task by vote.
- A function for the workers. They join with `client.Dial` and call `Run`
  over the inputs.

The workers reach the space only through MCP, so they can also run on
another machine. To do that, dial the coordinator's address instead of
localhost. Any MCP client, including Kiro, can take the same tasks by hand.
