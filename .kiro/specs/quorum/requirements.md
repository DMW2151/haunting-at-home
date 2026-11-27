# Requirements Document

## Introduction

In QUORUM(n, m), workers on a tuple space map a function over the inputs of
a job. Distinct workers answer each task, and a vote decides it. n workers
answer each task first. If a strict majority of them agree, their answer is
the output. If not, m more workers answer. A strict majority of all n + m
answers then decides. If there is still none, the most common answer of the
tiebreakers decides. QUORUM(1, 0) is the bag of tasks, which `srv.Farm`
makes.

QUORUM descends from BOINC's replication. BOINC sends a work unit to
distinct hosts. A validator accepts the result that a quorum agrees on, and
more replicas go out when the hosts disagree.

## Glossary

- **Quorum**: `srv.Quorum`, the protocol on a Space.
- **Job**: one run of the protocol over a list of inputs. The name of a Job
  is unique in its Space.
- **Task**: the tuple ("task", job, id, input), for id from 0 to the number
  of inputs less one.
- **Worker**: a client that joins a Job with ("worker", job, name) and
  answers Tasks. Its name is unique in the Job.
- **Assignment**: the tuple ("assign", job, id, worker). The Coordinator
  writes it to ask the Worker to answer Task id.
- **Answer**: the tuple ("answer", job, id, worker, output).
- **Pill**: the Assignment ("assign", job, -1, worker). It tells the Worker
  that the Job is over for it.
- **Done**: the tuple ("done", job). It says that the Job is over.
- **Coordinator**: the client that runs `Decide` or `Run`. It writes the
  Tasks, makes the Assignments, counts the Answers and decides each Task.
- **n, m**: n is the number of Answers asked for first. m is the number of
  tiebreak Answers asked for when the first n have no Strict majority.
- **Equal**: two outputs are Equal if they are equal as JSON once decoded as
  Outs. A field that Out lacks therefore splits no vote.
- **Strict majority**: an output Equal to more than half of a list of
  Answers.
- **Eligible**: a Worker is Eligible for a Task if it holds no open
  Assignment and has not answered the Task.
- **Deadline**: how long a Worker may be silent before it is Quiet.
- **Quiet**: a Worker is Quiet if it has not joined or answered for the
  Deadline, counted from its latest Assignment if that is later.

## Requirements

### Requirement 1: The protocol is tuples

**User Story:** As a worker in any runtime, I want the protocol to be tuples that I can read and write, so that I can take part through the MCP tools with no library.

#### Acceptance Criteria

1. THE Quorum SHALL use only the tuples of the Glossary.
2. THE Quorum SHALL let a Worker that uses only Out, Rd, Take and Finish on those tuples take part as `Work` does.

### Requirement 2: Assignment

**User Story:** As the runner of an eval, I want distinct workers to answer each task, one task at a time each, so that the answers are independent and a slow worker holds up nothing.

#### Acceptance Criteria

1. THE Coordinator SHALL assign a Task only to a Worker Eligible for it, so that no Worker answers a Task twice.
2. WHEN a Worker holds no open Assignment, THE Coordinator SHALL assign it the oldest undecided Task that it is Eligible for and that has fewer Answers and open Assignments than it needs.
3. WHILE fewer Workers are Eligible for a Task than it needs, THE Coordinator SHALL assign it to the Workers there are. It SHALL make the other Assignments as Workers join or become free.
4. WHEN the Coordinator assigns a Task, THE Coordinator SHALL choose at random among the Workers Eligible for it, so that one Caller with many names cannot count on answering a Task with all of them.

### Requirement 3: Decision

**User Story:** As the runner of an eval, I want the vote of the answers of a task to decide its output, and nothing else, so that I can trust and compare it.

#### Acceptance Criteria

1. WHEN the first n Answers of a Task have a Strict majority, THE Coordinator SHALL decide the Task with it.
2. WHEN the first n Answers of a Task have no Strict majority, THE Coordinator SHALL ask for m more. It SHALL decide the Task with the Strict majority of all n + m Answers if there is one.
3. WHEN all n + m Answers have no Strict majority, THE Coordinator SHALL decide the Task with the output most common among the m tiebreak Answers. If m is 0, it SHALL use the output most common among all the Answers. If several outputs tie, it SHALL use the earliest.
4. THE Coordinator SHALL count only an Answer from a Worker that holds an open Assignment of its Task. It SHALL ignore a second Answer, an Answer with no Assignment, and an Answer after the Task is decided.
5. THE Quorum SHALL return each Task's output in Task order. With each output, it SHALL return the Answers the Task was decided from, with their Workers, in the order they were counted.
6. WHERE `Decided` is set, THE Coordinator SHALL give it each decision once, as it decides. It SHALL stop with any error that `Decided` returns.

### Requirement 4: Faults

**User Story:** As the runner of a job on machines that fail, I want tasks to finish when workers vanish, so that one dead worker cannot stop the job.

#### Acceptance Criteria

1. THE Worker SHALL take each Assignment under a Lease of `Quorum.Lease`, which is one minute by default. It SHALL renew the Lease while it works and finish it after it writes its Answer.
2. WHEN a Worker is Quiet, THE Coordinator SHALL withdraw its unclaimed Assignments, including any that a lapsed Lease returned. It SHALL offer their Tasks first to the Workers it has not withdrawn from since they last answered.
3. WHILE a Worker holds an Assignment under a Lease, THE Coordinator SHALL leave it with that Worker.
4. WHILE the Coordinator runs and at least n + m Workers keep working, THE Coordinator SHALL decide every Task.

### Requirement 5: Termination

**User Story:** As a worker, I want to stop when the job is over, so that no one has to kill the workers of a job.

#### Acceptance Criteria

1. WHEN every Task is decided, THE Coordinator SHALL write Done and a Pill for every Worker that joined. A Worker that takes its Pill SHALL return.
2. WHEN a Worker joins after Done, THE Worker SHALL return.
3. WHEN the context of the Coordinator or of a Worker is done while it waits, THE Coordinator or THE Worker SHALL return an error that wraps the error of the context.

### Requirement 6: The farm

**User Story:** As a Go program that maps a deterministic function, I want the bag of tasks by its name, so that I need not think about votes.

#### Acceptance Criteria

1. `srv.Farm` SHALL be QUORUM(1, 0). The output of each Task SHALL be the one Answer it asks for.
