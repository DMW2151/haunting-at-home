# gsm8k

gsm8k is the second app on the skeleton. Workers that all run one local
language model answer GSM8K's grade-school math problems under QUORUM(n, m),
which is `srv.Quorum`. n workers answer each problem. If most of them agree,
their answer is the decision. If not, m more workers answer to break the tie.
`-n 1 -m 0` is the farm, where one worker's answer is the decision.

```sh
ollama pull smollm2:1.7b
go run ./apps/gsm8k -problems 50 -n 2 -m 1
```

The app reports the accuracy of the decided answers. From the same model
calls, it also reports the accuracy of each problem's first answer alone.
`-serve` and `-join` run the space and coordinator apart from the workers, as
in queens. `deploy/` runs the eval on DigitalOcean GPU nodes with one
`terraform apply`. An answer is graded right when its final number matches
exactly. The model generates for one worker at a time, so the machine only
needs to hold one model.

Workers of one model differ only by their seeds, so QUORUM(n, m) here is
self-consistency spread across workers. Workers that run different models
vote more independently, as in [`apps/archive`](../archive).

## Cloud runs (2026-11-23)

These runs used the first 200 problems at temperature 0.7, on one H100 with
32 workers (`deploy/`).

| model | QUORUM(2, 1) | farm |
|---|---|---|
| smollm2:1.7b | 89 (44.5%) | 73 (36.5%) |
| qwen2.5:7b | 183 (91.5%) | 186 (93%) |

The vote helps the small model, which often disagrees with itself. It does
not help the strong one. qwen's first two workers agreed on 175 of the 200
problems. Each cell is one run of 200 problems, with about ±3.5 points of
sampling noise, so qwen's gap of 3 problems is noise. Within a QUORUM run,
the first counted answer does not stand in for the farm. First answers lean
toward short answers, which are more often right. smollm2's first answers
scored 88, against the farm's 73.

### A sweep across model sizes (2026-11-23)

This sweep used the same setup with one run per cell (`deploy/sweep.sh`). The
last column counts how often QUORUM's first two answers agreed.

| model | farm | QUORUM(2, 1) | first two agreed |
|---|---|---|---|
| smollm2:360m | 10 (5%) | 23 (11.5%) | 10 |
| smollm2:1.7b | 67 (33.5%) | 75 (37.5%) | 53 |
| qwen2.5:1.5b | 126 (63%) | 134 (67%) | 113 |
| qwen2.5:3b | 164 (82%) | 171 (85.5%) | 148 |
| qwen2.5:7b | 181 (90.5%) | 188 (94%) | 192 |

The vote helps every model here, by 1.5 to 6.5 points. It helps most where
the first two answers disagree most. smollm2:1.7b's two runs differ by 3 to 7
points. It scored 73 and 67 alone, and 89 and 75 by vote. Read each cell as
one draw.

## Pilot under the earlier review protocol

The pilot used the first 50 problems with `smollm2:1.7b` at temperature 0.7
and 3 workers. An author's answer was accepted when 2 other workers re-solved
the problem to the same number. The pilot took 150 calls and 21 minutes. The
authors alone were right on 11 problems (22%). Of the 9 accepted answers, 7
were right (78%), but only 18% of the problems got an answer. QUORUM(2, 1)
answers every problem.

The data is GSM8K's test split (Cobbe et al., 2021), under the MIT license.
See [data/LICENSE](data/LICENSE).
