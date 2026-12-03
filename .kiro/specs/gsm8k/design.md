# Design Document

## Overview

The coordinator holds a space and calls `Quorum.Decide` over the Problems.
Each Worker runs `Quorum.Work`, and its function solves a Problem with the
Worker's seed. The App grades the decided Answer and the first Answer of
each Problem, from the same calls. `-n 1 -m 0` is the farm, where the
Answer of one Worker is the decision.

## Architecture

    coordinator:  srv.NewQuorum(n, m).Decide runs over the Problems, then the App grades
    worker w:     Quorum.Work(w) solves with w's seed and answers the number, or ""
    model:        Ollama runs OLLAMA_NUM_PARALLEL requests at once, one by default, and queues the rest

The Workers of one Model differ only in their seeds, so their samples are
independent given the Problem. QUORUM(n, m) is then self-consistency (Wang
et al., 2022) across Workers. Workers of different models vote more
independently, as in the archive.

A Worker waits inside its work while its request is in Ollama's queue.
While it waits, it holds the lease of its assignment, which `Quorum.Work`
renews.

## Components and Interfaces

- `answer(s) (float64, bool)` returns the number at the end of a solution.
- `model` is an Ollama chat client. It has an HTTP timeout of five minutes,
  which includes the wait in Ollama's queue. `solve(ctx, question, seed)`
  returns the text of a solution. If `heard` is set, it hears each Answer.
- `work(ctx, s, lm, q, prefix, workers)` runs k Workers, local or over MCP.
- `eval(ctx, s, lm, problems, q, workers)` runs the coordinator and its
  local Workers under `Space.Sweeping`, and grades the Decisions. A Worker
  that fails stops the run with its error.
- `grade(problems, decisions, n)` is the pure function that makes the Tally
  from the Decisions. `eval` calls it. It is split out so that a property
  can draw Decisions without a model.
- `-serve` and `-join` run the space and the coordinator apart from the
  Workers. `deploy/` runs the eval on DigitalOcean GPU nodes.

## Data Models

- A task is an `attempt{Problem, Question}`. It holds the index of the
  Problem, which seeds the Worker, and the question.
- An output is the Answer as text. It is "" if the solution has no number.
- The tally is `{Problems, Right, FirstRight, Agreed}`.

## Correctness Properties

### Property 1: Answers are read as numbers

`answer` returns the number at the end of a solution. The number may have
separators, a sign, a currency sign or decimals. It may follow "####" or
"Answer:", or it may end a solution that has other numbers before it. Every
reference solution in the data has an Answer. Test: `TestAnswer`
(property).

**Validates: Requirements 1.1, 1.2, 1.3**

### Property 2: The tally follows from the decisions

For any problems, and for any Decisions of them with n and each answer in
the Decision drawn from a small set that holds the reference Answer, `grade`
counts Right, FirstRight and Agreed as the criteria say. For the farm, n = 1
and m = 0, Right equals FirstRight and Agreed equals Problems. Test:
`TestGrade` (property).

**Validates: Requirements 2.1, 2.2, 2.3**

### Property 3: A Model that fails costs the run or one Worker

A fake Ollama, served by `httptest`, answers `/api/chat` with a status of
500. When the only local Worker asks it, the run stops with an error and no
Tally. A Worker that joined over a served space and asks it returns an
error. The Worker that joins after it, with a short Deadline in the Quorum,
then decides every Problem and returns nil. Tests:
`TestModelFailureStopsTheRun` and `TestModelFailureCostsOneWorker`.

**Validates: Requirements 3.1, 3.2, 3.3**

### Property 4: An answer with no number is a vote that is never right

A fake Ollama that answers each request with text that has no number gives
every Worker the Answer "". Each Problem is decided with "", is counted in
Agreed, and is not counted in Right. Test: `TestNoNumberIsAVote`.

**Validates: Requirements 3.4**

### Property 5: Refused input starts no work

`eval` with n = 0, or with m < 0, returns the error of QUORUM and the space
holds no task. `problems(0)` is empty, `problems` of more than the test set
returns all 1319, and `grade` of no Problems gives zeros. Tests:
`TestEvalRefusesQuorum` and `TestProblemsCount`.

**Validates: Requirements 4.2, 4.3**

## Deployment

- In `deploy/`, a worker pod runs Ollama on its node's GPU beside the
  Workers. Ollama pulls the model and marks /shared/ready. The Workers wait
  for that mark and then join. When they take their pills, they mark
  /shared/done, which stops Ollama, so the pod completes.
- Each of Ollama's slots holds about 0.8 GB of cache for smollm2:1.7b, so
  one H100 fits far more than 32 Workers. Ollama also keeps each slot's
  finished prompts in host memory, about 70 MB each, so the pod's memory
  limit is above 8 GiB.
- The space is a ClusterIP Service, because MCP here has no authentication.

## Error Handling

- A solution with no number gives the Answer "". That Answer is never
  right, but it still votes.
- If Ollama fails, the Worker's work fails. `Quorum.Work` releases the
  assignment, and the Worker returns the error. In the coordinator's
  process, the first failed Worker stops the run. A Worker that joined over
  MCP ends its own process, and its assignment goes to another Worker
  after the Deadline of the Quorum.
- Fewer than n + m local Workers, with no `-serve` or `-join`, is a usage
  error, because the Workers of a tiebreak must be distinct.

## Lineage

- In Linda, Workers share a space and never address each other. QUORUM
  decides the vote.
- Self-consistency (Wang et al., 2022) and sampling and voting (Li et al.,
  2024) find that agreed samples of one model are more often right than one
  sample. Chen et al. (2024) find that the gain can reverse on hard
  problems.
- BOINC replicates work to distinct hosts and accepts a result by
  agreement.

## Testing Strategy

A fake Ollama is an `httptest.Server` that serves `/api/chat` in the shape
of `api.ChatResponse`. It needs no model, so the tests run on any machine.
The test that loses a Worker sets a short Deadline in its Quorum, so that
the assignment of the failed Worker is withdrawn at once.

Requirement 4.1 is in `run`, which exits the process. It is checked by
running the command with too few workers.

**Not validated: Requirements 4.1**
