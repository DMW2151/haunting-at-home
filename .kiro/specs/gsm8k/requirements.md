# Requirements Document

## Introduction

gsm8k runs GSM8K under QUORUM(n, m). Language-model workers answer
grade-school math problems. n workers answer each problem, m more break
ties, and the coordinator decides by vote. The App compares the accuracy of
the decided answers with the accuracy of the first answer alone.

The App uses only a space and `srv.Quorum` from the skeleton, and a model
served by Ollama. An answer is graded by an exact match on its final
number, so the App needs no judge model and no sandbox.

## Glossary

- **App**: the command in `apps/gsm8k`.
- **Problem**: a GSM8K test question and its reference solution, which ends
  with "#### " and the Answer.
- **Worker**: a named worker of the App that runs `Quorum.Work` with the
  Model.
- **Model**: the language model that the Workers share, served by Ollama.
- **Answer**: the number at the end of a solution.
- **Decision**: the output that QUORUM decides for a Problem, with the
  Answers it was decided from, in the order they were counted.
- **Tally**: the counts of a run, which are Problems, Right, FirstRight and
  Agreed.

## Requirements

### Requirement 1: Grading

**User Story:** As a reader of the eval, I want answers graded by their final number, so that the score needs no judge.

#### Acceptance Criteria

1. THE App SHALL read the Answer of a solution as the number after its last "####" or "Answer:", or, if it has neither, as its last number.
2. THE App SHALL read a number with thousands separators, a leading currency sign, a sign, a decimal part or a trailing period as the number itself, and SHALL compare Answers as numbers.
3. THE App SHALL read an Answer from every reference solution in its data.

### Requirement 2: The tally

**User Story:** As a reader of the eval, I want the tally to follow from the Decisions, so that the comparison of the vote with one Answer is sound.

#### Acceptance Criteria

1. THE App SHALL count a Problem in Right if the output of its Decision equals the Answer of its reference solution.
2. THE App SHALL count a Problem in FirstRight if the first Answer of its Decision equals the Answer of its reference solution.
3. THE App SHALL count a Problem in Agreed if its Decision holds n Answers, so that the first n Answers decided it and no tiebreaker answered.

### Requirement 3: A failing Model

**User Story:** As the runner of an eval on machines that fail, I want a failure of the Model to stop the run with its error, or to cost only the Worker that met it, so that a wrong tally never comes from a broken run.

#### Acceptance Criteria

1. WHEN a request of a Worker to the Model fails, THE Worker SHALL release its assignment and return the error. A request fails if Ollama cannot be reached, answers with an error, does not have the Model, or does not answer in five minutes.
2. WHEN a Worker of the coordinator's process fails, THE App SHALL stop the run and return the error. It SHALL report no Tally and SHALL exit with a status that is not 0.
3. WHEN a Worker that joined over MCP fails, THE App SHALL end only the process of that Worker. The coordinator SHALL decide each Problem with the Workers that remain, as QUORUM does when a Worker is quiet.
4. IF a solution has no number, THEN THE Worker SHALL answer "". THE App SHALL count that Answer as a vote, and SHALL never count it as right.

### Requirement 4: Refused input

**User Story:** As a user, I want a request that cannot be answered refused at once, so that no Worker asks the Model for it.

#### Acceptance Criteria

1. IF neither -serve nor -join is given and fewer than n + m local Workers are asked for, THEN THE App SHALL print its usage and exit with status 2, because a tiebreak needs distinct Workers.
2. IF n is less than 1, or m is less than 0, THEN THE App SHALL return the error of QUORUM and SHALL write no task.
3. WHERE -problems is more than the Problems of the test set, THE App SHALL use all of them. WHERE it is 0, THE App SHALL report a Tally of zeros, with 0% for each percentage.
