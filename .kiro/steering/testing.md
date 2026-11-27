---
inclusion: always
---

# Testing

Code without a rigorous test is removed, not kept for later. State a
guarantee, then prove it. Where you can, prove it with a rapid property
instead of many examples. Keep tests short. Each test covers one
requirement, has a one-line doc comment and makes only the assertions that
requirement needs.

These are the models.

- In `tuplespace/tuplespace_test.go`, `machine` holds the actions of
  `TestStateMachine`, and `oracleMatch` specifies matching.
- In `tuplespace/policy_test.go`, `TestPolicyMatches` and
  `TestPolicyIsSound` check a policy against the matching of the space.
  `TestGuardRefinesSpace` checks a guarded space against an open one.
- In `client/client_test.go`, `TestClientIsFaithful` checks that the same
  operations give the same results in process and over MCP.
- In `srv/quorum_test.go`, `TestDecisionsFollowRules` checks that the
  decision rule holds with dying, late, slow, duplicate and unasked
  workers. n = 1, m = 0 is the farm.

## Conventions

- The tests of `foo.go` are in `foo_test.go`, and its benchmarks are in
  `foo_bench_test.go`. A test that needs a client over MCP is in `client`.
- Do not write a test helper that a known package already provides. Use
  `go-cmp` for diffs and the `x/` modules where they fit. Add the module.
- In rapid, use `StateMachineActions` with a model whose `Check` is the
  invariant. Use `SyncTest` for time. Use `OneOf`, `SampledFrom` and `Just`
  to bias toward hard cases. Each action draws all its values before it
  changes the model. Draw from small domains, so that values collide.
- For time, use `synctest.Test` and `synctest.Wait`. The goroutines of a
  test exit before its bubble ends. Production code has no injectable
  clocks and no test hooks.
- `done` is a cancelled context, and it makes a blocking call check once.
  Use it only in tests of the blocking calls. Code that checks once uses
  `Rdp` or `Inp`, because over MCP a cancelled context aborts the call.
- Matching is JSON equality, so `1` equals `1.0`. Compare canonical JSON
  with `jsonOf`, not Go values.
- An external test that needs an unexported value gets it from an
  internal test file of the package, as `srv/srv_test.go` exports
  `QuorumCounts`.

## Failures

- rapid writes a fail file under `testdata/rapid/` of the package.
  Reproduce with `-run '^Name$' -rapid.failfile=<path>`. Fix the cause and
  keep the file: rapid replays it.
- Do not weaken a property or the model to pass. If a property is wrong,
  say so and change the spec with it.
- Do not plant bugs or run mutation sweeps unless the user asks in that
  turn.
