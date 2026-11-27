# queens

queens counts N-Queens solutions on the farm, which is QUORUM(1, 0). Each
task is one placement of the first rows. Workers count the solutions for each
task, and the coordinator sums them. The total is checked against OEIS
A000170.

    go run ./apps/queens -n 14 -workers 8                 # in one process
    go run ./apps/queens -serve :7777 -n 15 -workers 0    # serve a job
    go run ./apps/queens -join http://localhost:7777/mcp  # join it as workers

`deploy/` runs a served job on DigitalOcean Kubernetes. Its README has the
steps.

## Scaling (2026-11-22)

This run counted 18-queens at depth 3, which makes 3,420 tasks. It ran on 7
c-4 nodes with one 1-CPU pod per worker. It used the earlier bag-of-tasks
farm and a scaling script that has since been removed.

| workers | wall | speedup |
|---|---|---|
| no space (sequential) | 588.4 s | 1.00 |
| 1 | 581.0 s | 1.01 |
| 2 | 300.8 s | 1.96 |
| 4 | 158.7 s | 3.71 |
| 8 | 83.3 s | 7.06 |
| 16 | 46.8 s | 12.58 |

In the cluster, a task's MCP round trips take about 2.7 ms. That is about
1.5% of the time an 18-queens task takes.
