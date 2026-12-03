# gsm8k

gsm8k runs the GSM8K grade-school math eval under QUORUM(n, m). Workers
that ask one local model answer each problem. n workers answer it, and if
they disagree, m more break the tie. `-n 1 -m 0` is the farm, where one
answer decides.

    ollama pull smollm2:1.7b
    go run ./apps/gsm8k -problems 50 -n 2 -m 1

The app reports the accuracy of the decided answers, and of each problem's
first answer alone. An answer is right when its final number matches.
`-serve` and `-join` split the space from the workers, as in queens. Its
guarantees are in [`.kiro/specs/gsm8k`](../../.kiro/specs/gsm8k).
[`deploy/`](deploy) runs the eval on DigitalOcean GPU nodes.

## Results

The first 200 problems, at temperature 0.7, on one H100 with 32 workers.
Each cell is one run. In `farm`, one answer decides each problem. `QUORUM(2, 1)` is two answers
first, and a third when they disagree.

| model | farm | QUORUM(2, 1) |
|---|---|---|
| smollm2:360m | 5% | 11.5% |
| smollm2:1.7b | 33.5% | 37.5% |
| qwen2.5:1.5b | 63% | 67% |
| qwen2.5:3b | 82% | 85.5% |
| qwen2.5:7b | 90.5% | 92% |

The vote helps every model, most where its workers disagree most. Workers
of one model differ only by their seeds, so this is self-consistency spread
across workers. Each worker's seed comes from its name and the problem
number, and the names are stable in a run.

The data is GSM8K's test split (Cobbe et al., 2021), under the MIT license.
See [data/LICENSE](data/LICENSE).
