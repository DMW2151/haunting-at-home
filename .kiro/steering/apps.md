---
inclusion: fileMatch
fileMatchPattern: "apps/**"
---

# Applications

An app is the visible use of the space. Each app has its own folder in
`apps/`. An app with a guarantee to keep has a spec in
`.kiro/specs/<app>/`.

## Layout

- `main.go` has the flags and the modes. An app with a coordinator has
  `-serve`, which runs the space and the coordinator, and `-join`, which
  runs workers.
- The other `.go` files have the tasks, the work function and the outputs.
- The `*_test.go` files have a test for each requirement of the spec.
- `README.md` says what the app does and how to run it locally.
- `deploy/` runs the app on DigitalOcean, with Terraform for a cluster or
  a `doctl` script for droplets. Its `README.md` says what it creates,
  what it costs and how it is destroyed.

## Building on the server

- Pick the protocol by its constructor. Use `srv.Farm[In, Out]()` for
  independent tasks and `srv.NewQuorum[In, Out](n, m)` for answers by vote.
  Both return a `srv.Quorum`, so an app changes protocol in one line.
- The coordinator calls `Run` or `Decide`. Workers call `Work`, or
  `Workers` for k of them. Set `Lease` for long work and `Decided` to act
  on each decision as it is made.
- A job ends only when every task is decided. The coordinator leaves a
  leased assignment with its holder. So a holder that stops answering at
  the end of a job stalls every worker until its lease lapses. Keep the
  leases of callers you do not run short, about a minute, and have them
  renew while they work.
- Run the coordinator in the process of the space, under
  `Space.Sweeping`, so that a lapsed lease returns its task. Workers join
  over MCP with `client.Dial`, as any agent does.
- A served app gets /metrics from `srv`. It adds its own counts with
  `prometheus.MustRegister`.
- A public space gets a `tuplespace.Policy`, written in Go in the app, as
  in `apps/archive/policy.go`. Tokens come from outside the code as a
  secret.

## Tests

- Run every model call against a stand-in server in the test, never a
  real model.
- Test the app through its tuples. Run a coordinator and workers over MCP,
  and check the outcome that the spec requires.
- Keep data for tests in the tests.

## A new app

1. If the app has a guarantee to keep, write its `requirements.md` and
   `design.md`.
2. Write the code and its tests together.
3. Run `make full`.
4. Add `deploy/` only if the app runs on more than one machine.
