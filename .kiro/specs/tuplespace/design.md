# Design Document

## Overview

`tuplespace` is the core. It holds the Space, which has no MCP and no I/O,
and the policy of a served space. The Space is the only validator. A Tuple
or Template means the same in Go and as JSON, so an agent in any language
joins over the wire with the same semantics. The policy is a Guard around
the Space. It checks each call of a Caller against the Caller's Role before
it passes the call on. `srv` puts the Guard between the wire and the Space.
Code in the process of the Space, such as a coordinator, calls the Space
directly.

## Architecture

Inside the Space, one mutex guards all state. Each operation first returns
the Tuples of expired Leases, then acts. Blocked callers wait on a channel
that is closed and replaced when a Tuple is Stored. A caller reads the
channel in the same critical section as its failed match, so no wakeup is
lost. `Rd`, `In` and `Take` wait, and `Rdp` and `Inp` check once. All of
them use `try`, which makes one attempt under the mutex.

    request ──▶ Guard: rate ─▶ Clauses ─▶ limits ─▶ holder ──▶ Space
                (Caller from the context, named by Policy.Admit)

## Components and Interfaces

`Interface` lists the operations. `*Space`, `*Guard` and `*client.Space`
implement it. `Renew`, `Finish` and `Release` take a context that they do
not use, so that a Space implements it.

- `Op` names the operations (`OpOut`, `OpRd`, ..., `OpExpire`). A Change
  reports an Op, and a Clause names one. In a Clause, `OpAny` is every
  operation. An Op's String is the name of its tool.
- `Allow` and `Deny` build a Clause from an Op and a Pattern, which is a tag
  and fields. A Clause with no Pattern applies to any Tuple. There is no
  policy file and no parser, because the compiler checks a Policy.
- `Policy.Admit(ctx, token, session)` returns the context of the Caller of a
  request. `CallerOf(ctx)` reads it.
- `Caller.Allows(op, tmpl)` decides a request. It reads the Clauses of the
  Role, with Me as the Name of the Caller, and skips each Clause that does
  not apply. If the first Clause that applies denies, the request is
  denied. A Clause that applies, allows and covers tmpl allows the request.
  A Clause that allows but does not cover tmpl is passed over, and later
  Clauses judge the rest of tmpl. For a Tuple, overlap, covering and
  matching are the same, so the first Clause that matches it decides, as in
  a match expression. A Template that only a union of Clauses covers is
  denied. The policy is sound but not complete.
- The policy is sound for this reason. If tmpl is allowed at Clause k, the
  Pattern of Clause k matches each Tuple t that tmpl matches. Each Clause
  before k that matches t overlaps tmpl, so it allows. So the first Clause
  that matches t allows it.
- `Template.Covers` and `Template.Overlaps` compare compiled Templates
  field by field. A Formal of type "" covers anything. A Formal of type T
  covers a Formal of type T or a literal of type T. A literal covers only an
  equal literal. Two fields overlap if both are Formals of compatible types,
  if a Formal matches the literal of the other, or if the literals are
  equal. Fields are independent, so both relations are exact.
- `NewGuard(space)` returns a `*Guard`, which implements `Interface`. The
  Caller's `rate.Limiter` (`golang.org/x/time/rate`) admits each call. Then
  the Guard asks the Clauses and checks the limits. A call with no Caller
  is forbidden. For a Take, the Guard records the Holder and the expiry of
  the Lease. Renew, Finish and Release check them and answer
  ErrUnknownLease to anyone else. So a Lease ID seen in the viewer is
  useless to another Caller.

## Data Models

- Stored Tuples are partitioned by shape, which is their tag and number of
  fields. A map goes from each shape to a B-tree of the Tuples of that
  shape, ordered by arrival number. No empty tree is kept. A Template can
  match only Tuples of its own shape, so a match scans one tree, oldest
  first. A Tuple that returns from a Lease keeps its entry, and so its
  arrival number and position.
- Live Leases are in a map from ID to the entry of the Tuple and its
  expiry, and in a B-tree ordered by expiry. So the expiry of Leases costs
  O(log n) for each expired Lease, and nothing when none has expired. The
  `Check` of `TestStateMachine` asserts that the map and the tree hold the
  same Leases, and that each stored Tuple is in the tree of its shape.

## Correctness Properties

Each property names the tests that prove it. A rapid test is marked
(property). The others are examples, which stand in for a property until
one is written.

### Property 1: Matching is JSON equality

For every Tuple and Template, Rd on a Space that holds only the Tuple
succeeds if and only if the oracle says the Template matches. The oracle
requires equal tags and equal numbers of fields. Each literal must have
the same canonical JSON as its value, and each Formal's type must name the
JSON type of its value. Test: `TestMatchingIsJSON` (property).
`TestEqualIsDeepEqual` (property) checks the comparison that matching uses
on its own. It agrees with `reflect.DeepEqual` on normalized values, so a
failure of the comparison shows there before it shows in a match.

**Validates: Requirements 1.2, 2.1, 2.2, 2.3**

### Property 2: A template means the same on the wire

For every Template, one of two things holds. Either the encoding fails with
ErrInvalidTemplate and the Template is invalid, or the encoding is the
array of its tag and fields. In the second case, the encoding decodes to a
Template that is valid if and only if the original is, and that compiles to
the same Template. Test: `TestTemplateWire`
(property).

**Validates: Requirements 2.6, 3.1, 3.2, 3.5**

### Property 3: A tuple means the same on the wire

For every Tuple, the encoding is the array of its tag and fields. Out
accepts both the Tuple and its decoded encoding if and only if no field is a
Formal or has the shape of one. It then stores the same Tuple for both.
Test: `TestTupleWire` (property).

**Validates: Requirements 1.2, 1.4, 3.1, 3.3**

### Property 4: The Space refines its model

For every sequence of Out, Rd, In, Rdp, Inp, Take, Renew, Finish, Release,
Sweep and clock advances, each result equals the result of the model. A
match is the oldest in arrival order. A Lease has a new ID and expires
exactly ttl from the call. ErrUnknownLease comes back exactly for the IDs
that the model has ended or expired. Test: `TestStateMachine` (property,
under `rapid.SyncTest`).

**Validates: Requirements 1.1, 4.1, 4.2, 4.4, 4.6, 5.1, 5.2, 5.3, 5.4, 5.5, 5.7, 6.3, 6.4, 7.1**

### Property 5: Conservation

After each action of Property 4, each written Tuple that In, Inp or Finish
has not removed is either Stored or Leased, exactly once. No Lease that the
model has ended or expired is held. Under concurrent Take and Release, each
Tuple is finished exactly once. Tests: `TestStateMachine` (property, in its
`Check`) and `TestConcurrentTakeIsExactlyOnce`.

**Validates: Requirements 6.1, 6.2**

### Property 6: Isolation

A change to a value after it is written changes nothing in the Space. Nor
does a change to a Tuple or Lease after it is received. This holds even
when readers race removers. Tests: `TestCloneIsACopy` (property) and
`TestConcurrentIsolation` (under -race).

**Validates: Requirements 4.5**

### Property 7: Blocked callers wake

A caller blocked on a Template returns when a matching Tuple is Stored. Out
and Release store Tuples, and so do Sweep and Run when they return the
Tuple of an expired Lease. Tests: `TestNoLostWakeups`,
`TestReleaseWakesBlockedCaller` and `TestRunSweeps`.

**Validates: Requirements 4.3, 7.2, 7.3**

### Property 8: Expiry is eager

A Tuple whose Lease has expired is visible to the next operation, before
any sweep. Test: `TestStateMachine`, whose Sleep action expires Leases that
the next action must see.

**Validates: Requirements 7.1**

### Property 9: Invalid input fails with its sentinel

Empty tags, Formals in Tuples, fields that do not encode, inexact
integers, unknown Formal types, Formals nested in literals, malformed wire
values and a zero lease duration are each refused with the right error.
Test: `TestInvalidInput`.

**Validates: Requirements 1.3, 1.5, 2.4, 2.5, 3.4, 5.6**

### Property 10: Every change is observed

An observer gets each change in order, each with the Lease it concerns. It
gets nothing that is not a change. An Rd is not a change, and neither is a
Finish of an unknown Lease.
Test: `TestObserve`.

**Validates: Requirements 8.1**

### Property 11: Covers and overlaps are exact

For any Templates p and q over a small domain, p covers q if and only if p
matches each sampled Tuple that q matches. When p overlaps q, a witness
Tuple built from both matches both. The test matches with the Space itself,
by Out and Rd on a new Space. Test: `TestTemplateAlgebra` (property).

**Validates: Requirements 9.1, 9.2**

### Property 12: The policy decides tuples like a match

For any Clauses, Name and Tuple, the Tuple is allowed if and only if the
first Clause whose op fits and whose Pattern matches it allows it. Test:
`TestPolicyMatches` (property). `TestPolicy` shows by example that Allow
and Deny panic on a pattern that is not a Template.

**Validates: Requirements 10.1, 10.4, 10.6**

### Property 13: A permitted template reaches only permitted tuples

For any Clauses, Name and Template, if the Template is allowed, then each
sampled Tuple that it matches is allowed. Test: `TestPolicyIsSound`
(property).

**Validates: Requirements 10.2, 10.3**

### Property 14: The Guard refines the Space

For any Policy and sequence of calls by several Callers, a call that the policy
allows returns what the same call returns on an open Space. A call that it
denies returns ErrForbidden and leaves the Space as it was. A Renew, Finish
or Release of the Lease of another Caller returns ErrUnknownLease. Test:
`TestGuardRefinesSpace` (property).

**Validates: Requirements 10.5, 11.1**

### Property 15: Limits hold

The admitted calls of a Caller never exceed burst plus rate times elapsed
time, and the reported wait admits the next call. A Lease is capped at the
longest Lease of the Role. A Tuple larger than the size of the Role is
forbidden. Tests: `TestRate` (under `synctest`) and `TestLimits`. The
arithmetic of the rate belongs to `x/time/rate`. `TestRate` checks that
the Guard admits the burst and reports a wait that admits the next call.

**Validates: Requirements 11.2, 12.1, 12.2**

### Property 16: A policy in Go

A guest Role decides its calls as its Clauses say. A granted Token admits
its Caller with its Name and Role. Zero limits take their defaults. A
grant of a short sum, or of a Role that the Policy lacks, fails. Test:
`TestPolicy`.

**Validates: Requirements 13.1, 13.2, 13.3**

## Error Handling

- The sentinels are `ErrInvalidTuple`, `ErrInvalidTemplate`,
  `ErrUnknownLease`, `ErrForbidden` and `ErrRateLimited`. An error that
  reports one wraps it with `%w`, and its text starts with the text of the
  sentinel, so that `client` restores it over the wire.
- A blocking call with no match returns the error of its context.
- A lease duration that is not positive is a plain error.
- `ErrForbidden` means that the policy denies the request, the Tuple is too
  large or the Caller is unknown. `ErrRateLimited` means that the Caller is
  over its rate, and its text ends with the wait.
- A Caller with many Tokens or sessions is not handled. Random assignment in
  QUORUM makes a stacked vote harder but not impossible. See
  `.kiro/specs/quorum/`.

## Testing Strategy

- The race detector runs over the module, with
  `TestConcurrentTakeIsExactlyOnce`, `TestConcurrentIsolation` and
  `TestNoLostWakeups`.
- `make full` runs the properties of this package 20,000 times.
- The Guard runs only for calls over the wire, which cost tens of
  microseconds. It adds 2.5 µs (`BenchmarkAllows`).

## Lineage

A tuple space is a coordination language, separate from the computation
language (Gelernter and Carriero). This one stays close to Linda and
deviates only for a reason.

These parts are kept from Linda.

- out, rd and in, with actuals and formals in any position of a template.
- Blocking reads and removals are kept, and so are C-Linda's non-blocking
  rdp and inp. In Go they are Rdp and Inp. Over MCP they are rd and in with
  wait_ms 0. A Done context does not stand in for them, because over MCP it
  aborts the call before the call is made.
- Processes never address each other. The space is the only channel.

These are the deviations and their reasons.

- Leases add take, renew, finish and release. Agents crash and stall, and a
  tuple removed by a crashed agent would be lost with it. Take holds the
  tuple under a lease that returns it on expiry, as JavaSpaces returns an
  entry taken under a transaction whose lease expires. The cost is
  at-least-once processing (Requirement 5.7), so work should be idempotent
  or keyed by its input tuple.
- Every tuple has a required string tag in first position. Like the tuple
  type of the Event Heap, the tag names a family of tuples. With the number
  of fields, it partitions the store, as the kernel of C-Linda partitions
  its space by tuple signature, so a template scans only the tuples of its
  own shape.
- Fields are JSON values. The wire must be neutral to language, so that any
  MCP client can join. The types of JSON are the types of the formals, and
  JSON equality is matching.
- There is no eval. Linda's eval creates live tuples that compute. Here the
  processes are agents outside the space, so eval has no counterpart.
- The space has a policy. Law-Governed Linda (Minsky and Leichter) puts a
  controller between each process and the space. The access rights of KLAIM
  and the programmable tuple centres of TuCSoN are later relatives. Here the
  policy is Go, and it applies only at the wire.
