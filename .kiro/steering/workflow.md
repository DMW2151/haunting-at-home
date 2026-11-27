---
inclusion: always
---

# Workflow

Work in small steps. Finish each step. The user often stops to refine one
piece. Follow that.

## Specs

- A change to a guarantee of a package starts in its spec, in
  `.kiro/specs/tuplespace/`, `srv/`, `client/` or `quorum/`. First change
  the acceptance criterion (EARS), then its correctness property, then the
  model. Last, change the code and the Guarantees in the package doc
  together. A refactor or a doc fix needs no spec change.
- A new feature of the skeleton, or an app with a guarantee to keep, gets
  a `requirements.md` and a `design.md` in `.kiro/specs/<feature>/`. Each
  criterion is testable. Each property names its test in backticks and
  the requirements it validates. The design says what Linda and its
  successors do, and the reason for each deviation.
- Kiro writes `tasks.md` to plan a spec. No task is optional (`*`), and
  each task leaves the tree green. Delete `tasks.md` when its tasks are
  done, because `.kiro` holds rules and not history.

## Checks

| Event | Hook | Runs | If it fails |
|---|---|---|---|
| The agent writes a file | `format` | `make fmt` | Nothing happens. `make check` reports it. |
| The agent stops | `stop-check` | `make check` | The agent continues, with the failure. |
| A spec task starts | `task-check` | `make check` | The task does not start. |

Run `make check` after each change. A change is done when `make full`
passes and the Guarantees, the model and the spec agree. Do not stop with
`make check` red unless the user asks for it. If you do, say that it is
red and quote the failure.

## Ask first

Ask the user before you add a dependency, change the wire format, deviate
from Linda, or remove a guarantee.
