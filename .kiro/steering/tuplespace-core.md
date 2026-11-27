---
inclusion: fileMatch
fileMatchPattern: "tuplespace/**/*.go"
---

# Editing the core

The package doc lists the guarantees: conservation, order, expiry, the wire
form, and at-least-once leases. Keep each one true.

#[[file:tuplespace/tuplespace.go:1-39]]

- Each change of state happens under `s.mu`, after `s.expire()`.
- The removal of a tuple and its claim (for example, a new lease) happen in
  one critical section. A tuple is never in no state.
- Read `s.changed` in the same critical section as the failed match, or a
  wakeup is lost.
- Stored tuples do not change, and callers get deep copies (`Tuple.clone`),
  so a found tuple is safe to read outside `s.mu`.
- `s.stored` partitions stored tuples by shape, which is the tag and the
  number of fields. An empty shape has no tree, so delete a shape's tree
  with its last tuple.
- Each live lease is in `s.leased` and in `s.expiry`, ordered by expiry.
  End a lease with `s.end`. To change its expiry, delete it and insert it
  again. The `Check` of `TestStateMachine` asserts both invariants.
- `Rd`, `In` and `Take` wait. `Rdp` and `Inp` check once. All of them use
  `try`, one attempt under `s.mu`.
- A template means the same in process and on the wire, so a literal in
  the shape of a formal, {"?": type}, is invalid at any depth.
- Numbers are float64s. An integer beyond 2^53 rounds, both in process and
  on the wire. The doc says so, and no check catches it.
- The space is the only validator. Its errors wrap `ErrInvalidTuple`,
  `ErrInvalidTemplate` or `ErrUnknownLease`. Their text starts with the
  text of the sentinel, and `client` restores the sentinel from that
  prefix.
- `policy.go` decides with `Template.Covers` and `Template.Overlaps`, which
  must agree with matching. `TestPolicyIsSound` holds them to it.

Change the model (`tuplespace_test.go`), the code, the Guarantees above and
`.kiro/specs/tuplespace/` together. A change to matching, validation or the
wire form reaches MCP, so `TestClientIsFaithful` must still pass. See
`wire.md`.
