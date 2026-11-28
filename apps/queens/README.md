# queens

queens counts N-Queens solutions on the farm, which is QUORUM(1, 0). Each
task is a placement of queens on the first rows. Workers count the
solutions for each task, and the coordinator sums them. The tests check the
sums against [OEIS A000170](https://oeis.org/A000170).

    go run ./apps/queens -n 14 -workers 8                 # in one process
    go run ./apps/queens -serve :7777 -n 15 -workers 0    # serve a job
    go run ./apps/queens -join http://localhost:7777/mcp  # join it from another process

[`deploy/`](deploy) runs a job on DigitalOcean Kubernetes.

## Scaling

18-queens at depth 3 is 3,420 tasks. This run used c-4 nodes with one
1-CPU pod per worker.

| workers | wall | speedup |
|---|---|---|
| none (sequential) | 588.4 s | 1.00 |
| 1 | 581.0 s | 1.01 |
| 2 | 300.8 s | 1.96 |
| 4 | 158.7 s | 3.71 |
| 8 | 83.3 s | 7.06 |
| 16 | 46.8 s | 12.58 |

A task's MCP round trips take about 2.7 ms, or 1.5% of the task.
