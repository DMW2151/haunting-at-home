# Design Document

## Overview

`srv/quorum.go` is QUORUM(n, m), the protocol the server offers. The
protocol is a set of tuples, and the file is its Go binding.
`srv.NewQuorum[In, Out](n, m)` returns a `Quorum`. Its `Run` is the
coordinator of a job, and its `Work` is one worker. `srv.Farm[In, Out]()`
is `srv.NewQuorum(1, 0)`. Both return the same type, so an eval changes
protocol in one line.

## Architecture

    coordinator:  out ("task", job, id, input)               for each input
                  in ("worker", job, ?name)                  learn workers
                  out ("assign", job, id, worker)            oldest task, free worker
                  in ("answer", job, ?id, ?worker, ?output)  count
                  inp ("assign", job, id, worker), quiet     withdraw
                  out ("done", job); out ("assign", job, -1, w) for each worker
    worker:       out ("worker", job, me); rdp ("done", job)
                  take ("assign", job, ?id, me) under a lease, renewed
                  id is -1: finish, return
                  rd ("task", job, id, ?input); answer
                  out ("answer", job, id, me, output); finish

Linda has no negative match, so a worker cannot take "a task I have not
answered". Assignments addressed to workers by name are the canonical way
around that, and they let the coordinator keep workers distinct. The
coordinator owns its tally and talks only through tuples, as the
coordinators of Carriero and Gelernter do. It waits on two templates at
once, with one goroutine for each that feeds one loop.

Workers differ in speed by orders of magnitude. A Go function takes
microseconds, and an LLM agent takes minutes. So the coordinator assigns as
a BOINC scheduler does, when a worker has room. Each worker holds one
assignment. A worker that answers, or that is withdrawn from, gets the
oldest task it may answer. Withdrawal follows the silence of the worker,
not the age of the assignment, because withdrawal by age took work from
live, slow workers. A worker that is withdrawn from becomes a suspect. It
gets work after the others until it answers again. Among the free workers
for a task, the coordinator picks at random, so that one caller with many
names cannot count on answering a task with all of them.

The decision is a pure function of the answers of a task, in the order
they were counted. The strict majority of the first n answers decides. If
there is none, the strict majority of all n + m answers decides. If there
is still none, the plurality of the tiebreakers decides, or of all answers
if m is 0. Among tied outputs, the earliest wins. Outputs are equal when
they are equal as JSON once decoded as Outs, so a field that Out lacks
splits no vote.

To end a job, the coordinator writes ("done", job). Then it writes a pill
for each worker it knows. Then it removes and pills each ("worker", job, ?)
still in the space. A worker checks for done after it joins, so a worker
that joins too late for the coordinator to see finds done. A watcher that
holds the tuple of a worker when the coordinator stops puts it back, so
that the last sweep of the coordinator finds it.

## Components and Interfaces

- `Quorum[In, Out]{N, M, Deadline, Lease, Decided}`. `NewQuorum[In, Out](n,
  m)` leaves the Deadline and the Lease at their default, one minute each.
  `Decided(id, decision) error`, if set, gets each decision as it is made.
  An error that it returns stops `Decide`.
- `(Quorum) Decide(ctx, s, job, inputs) ([]Decision[Out], error)` runs
  the coordinator. A `Decision` holds the output of a task, and the workers
  and answers it was decided from.
- `(Quorum) Run(ctx, s, job, inputs) ([]Out, error)` returns the outputs of
  `Decide`.
- `(Quorum) Work(ctx, s, job, name, f) error` runs one worker, with a name
  unique in the job. It returns nil when it takes its pill or finds the job
  done.
- `(Quorum) Workers(ctx, s, job, prefix, k, f) error` runs k workers named
  prefix-0 to prefix-(k-1). Each calls f with its name. The first to fail
  stops the others, and `Workers` returns when all have returned.
- `srv.Farm[In, Out]()` returns `srv.NewQuorum[In, Out](1, 0)`.
- The counts of every coordinator in the process are unexported, and
  /metrics reports them. `.kiro/specs/srv/` covers the metrics.

## Data Models

The data are the tuples in the Glossary of the requirements. The tally of
each task is in the memory of the coordinator. It holds the task's open
assignments, the workers that answered, and the answers in the order they
were counted.

## Correctness Properties

### Property 1: Decisions follow the rules

The test draws n and m and enough workers to answer n + m times. It draws
each worker's answer to each task from a small domain, so that answers
collide. Some workers take one assignment and vanish, and some join late.
One worker answers twice, and one answers unasked. Every task is decided.
Its answers come from distinct working workers, and each is that worker's
answer to that task. There are n answers if the first n have a strict
majority, and n + m if not. The task's output is the output of the rule.
Every worker returns after the job, including a worker that joins after the
job ends. `Decided` gets each decision once, as `Decide` returns it.
Draws of n = 1 and m = 0 check the farm. Test: `TestDecisionsFollowRules`
(property, under `rapid.SyncTest`).

**Validates: Requirements 2.1, 2.2, 2.3, 2.4, 3.1, 3.2, 3.3, 3.4, 3.5, 3.6, 4.1, 4.2, 4.3, 4.4, 5.1, 5.2, 6.1**

### Property 2: Any client that follows the tuples can work

A worker written with only Out, Rd, Take and Finish answers beside `Work`,
over MCP through `client.Space`. Test: `TestForeignWorker`.

**Validates: Requirements 1.1, 1.2**

### Property 3: A done context ends the coordinator and the worker

With no worker, `Decide` waits. With no assignment, `Work` waits. When the
context is cancelled, each returns an error that wraps `context.Canceled`.
Test: `TestContextEndsCoordinatorAndWorker`.

**Validates: Requirements 5.3**

## Error Handling

- A worker whose function fails releases the assignment and returns the
  error. The task goes to another worker when the first is quiet.
- A malformed tuple with a tag of the protocol is removed and ignored.
- A crash of the coordinator is not handled. Its tally is in memory.
  Workers wait until they are stopped, and the tuples of the job stay in
  the space.

## Testing Strategy

The property drives a coordinator and workers in one `rapid.SyncTest`
bubble, so deadlines and leases cost no real time. It draws faults and
misbehavior, and checks each decision against the rule as the test
restates it. A worker written from the tuples alone, over MCP, checks the
wire protocol. No test makes `Decided` return an error, so the second
sentence of Requirement 3.6 is not checked.

**Not validated: Requirements 3.6 (its second sentence)**

## Lineage

- BOINC (Anderson, 2004) replicates work to distinct hosts. A minimum
  quorum must agree, and more replicas go out when the hosts do not agree.
  QUORUM keeps the distinct workers and the agreement. It changes two
  things. It asks for a fixed number of tiebreakers, and it takes the
  tiebreakers' answer when no majority forms.
- Linda gives the coordinator and workers of Carriero and Gelernter. With
  n = 1, QUORUM is their bag of tasks. Addressed tuples replace a negative
  match.
- Self-consistency (Wang et al., 2022) samples a model several times and
  takes the majority. QUORUM(n, m) does this across workers.
- In Jini and JavaSpaces, a lease that is not renewed means its holder is
  gone. In QUORUM, a worker silent for the Deadline is gone for its
  unclaimed work.
