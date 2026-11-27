# Requirements Document

## Introduction

queens counts the solutions of the N-Queens puzzle on the farm, which is
QUORUM(1, 0). Each task is one placement of queens on the first rows of the
board. Workers count the ways to complete each placement, and the
coordinator sums the counts. The app runs in one process, or as a served
space with workers on other machines.

## Glossary

- **App**: the command in `apps/queens`.
- **Placement**: the columns of queens on the first rows of an n×n board,
  where no two queens attack each other.
- **Depth**: the number of rows a Placement fills.

## Requirements

### Requirement 1: The count

**User Story:** As a user, I want the number of solutions for an n×n board, so that the workers do work whose answer is known.

#### Acceptance Criteria

1. THE App SHALL split an n×n board into one task for each Placement of its first Depth rows, for 1 ≤ n ≤ 18 and 0 ≤ Depth ≤ n.
2. THE App SHALL count, for each task, the ways to complete its Placement, and SHALL report the sum of those counts.
3. THE sum SHALL equal OEIS A000170 for n, at every Depth.

### Requirement 2: The workers

**User Story:** As an operator, I want workers to join over the network, so that the count runs on many machines.

#### Acceptance Criteria

1. WHERE -serve is given, THE App SHALL serve its space over MCP and run the coordinator.
2. WHERE -join is given, THE App SHALL run workers against a served space until they take their pills.

### Requirement 3: Refused input

**User Story:** As a user, I want a request that cannot be answered refused at once, so that no worker starts on it.

#### Acceptance Criteria

1. IF n is outside 1 to 18, or Depth is outside 0 to n, THEN THE App SHALL return an error that names n and Depth, and SHALL write no task.
2. IF both -serve and -join are given, or -serve is not given and fewer than one worker is asked for, THEN THE App SHALL print its usage and exit with status 2.

### Requirement 4: Failures of workers

**User Story:** As an operator of workers on machines that fail, I want the count to be right or to stop with an error, so that I never read a wrong sum.

#### Acceptance Criteria

1. WHEN a worker takes a task and then dies, THE App SHALL still report the sum for the whole board. The task returns to the space when its Lease lapses, and another worker counts it.
2. WHILE no worker is alive, THE coordinator SHALL wait and SHALL write no sum. It SHALL stop only when its context is done.
