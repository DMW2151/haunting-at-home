# Design Document

## Overview

queens is the bag of tasks (Carriero and Gelernter) on `srv.Farm`. The
coordinator writes one task for each Placement. Workers count the
completions of each Placement, and the coordinator sums the counts. The farm
makes the count fault tolerant, because the task of a worker that dies
returns to the space when its lease lapses.

## Architecture

    solve:   prefixes(n, depth) makes the tasks, and Farm.Run sums the outputs
    worker:  Farm.Work runs count(n, prefix), which backtracks over bitmasks

By default, the space, the coordinator and the workers are in one process.
`-serve` holds the space and the coordinator. `-join` runs workers against
a served space. `deploy/` runs a served job on DigitalOcean Kubernetes.

## Components and Interfaces

- `solve(ctx, s, n, depth, workers)` runs the coordinator and `workers`
  local workers under `Space.Sweeping`. It returns the sum and the number
  of tasks.
- `join(ctx, url, workers)` runs workers against a served space.

A task is a placement, which carries the board size, so a worker needs
nothing but the task. An output is the count of its completions.

## Correctness Properties

### Property 1: The counts sum to the known number

For every board up to n = 10 and every Depth, the counts of the Placements
sum to OEIS A000170 for n. Test: `TestCount`.

**Validates: Requirements 1.1, 1.2, 1.3**

### Property 2: Joined workers do all the work

A coordinator on a served space, with no local workers, sums to OEIS
A000170 using only workers that join over MCP. Each joined worker returns
nil when it takes its pill. Test: `TestServeAndJoin`. It uses examples,
because each run waits about a second for the workers to take their pills.

**Validates: Requirements 2.1, 2.2**

### Property 3: A request that cannot be answered writes no task

For an n outside 1 to 18, or a Depth outside 0 to n, `solve` returns an
error that names both, and the space holds no task. Test:
`TestSolveRefuses`.

**Validates: Requirements 3.1**

### Property 4: A dead worker loses no task

Beside the workers that count, one worker joins, takes an assignment and
never answers or renews it. The sum still equals OEIS A000170. The test
runs in a `synctest` bubble, so the Lease and the Deadline of the farm pass
at once. The dead worker writes the tuples of the protocol itself. Test:
`TestDeadWorkerLosesNothing`.

**Validates: Requirements 4.1**

### Property 5: A coordinator with no workers waits for its context

After an hour with no worker, `solve` has not returned. It returns only
when its context is cancelled, and then its sum is 0. Test:
`TestSolveWaitsForWorkers`.

**Validates: Requirements 4.2**

## Error Handling

No count overflows an `int` for n ≤ 18.

A worker that dies leaves its assignment under a Lease. The Lease lapses
after 30 seconds, and the coordinator withdraws the assignment from the
quiet worker after the Deadline of the farm, which is one minute. Another
worker then counts the task. The count of a task is a pure function of the
task, so a task counted twice gives the same sum.

With no worker, the coordinator waits. A served space with no local worker
is the intended way to wait for joined workers, so a timeout would be wrong
there.

## Testing Strategy

The farm's own guarantees are properties of `srv.Quorum`. They are in
`.kiro/specs/quorum/`. Property 4 checks that the app wires them, with the
Lease and the Deadline it chose.

Requirement 3.2 is in `run`, which exits the process. It is checked by
running the command with each wrong flag.

**Not validated: Requirements 3.2**
