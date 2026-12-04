# queens

queens counts N-Queens solutions on the farm, which is QUORUM(1, 0). Each
task is a placement of queens on the first rows. Workers count the
solutions for each task, and the coordinator sums them. The tests check the
sums against [OEIS A000170](https://oeis.org/A000170). Its guarantees are
in [`.kiro/specs/queens`](../../.kiro/specs/queens).

## Run it locally

You need Go 1.26 or later. This command counts 14-queens with the space,
the coordinator and eight workers in one process.

    go run ./apps/queens -n 14 -workers 8

To run the workers in other processes, serve a job in one terminal and
join it from the others. With `-workers 0`, the served job waits until a
worker joins. Watch it at http://localhost:7777/.

    go run ./apps/queens -serve localhost:7777 -n 15 -workers 0
    go run ./apps/queens -join http://localhost:7777/mcp -workers 4    # in each other terminal

The served space has no authentication. Serve it only on localhost or on a
private network.

### A crash loses no work

This script counts the solutions of 17-queens with four workers in two
processes. Five seconds in, it kills one process.

    go build -o /tmp/queens ./apps/queens
    /tmp/queens -serve localhost:7777 -n 17 -workers 0 & space=$!
    /tmp/queens -join http://localhost:7777/mcp -workers 2 &
    /tmp/queens -join http://localhost:7777/mcp -workers 2 & crash=$!
    sleep 5 && kill -9 $crash
    wait $space    # 17-queens: 95815104 solutions, 2786 tasks, about 75 s here

The count still matches A000170. The farm uses 30-second leases. The
killed workers' tasks return to the space when their leases lapse. The
coordinator notices the silence after its one-minute deadline and gives
their tasks to the workers left. So the job takes about a minute longer
than the 15 s it takes with no crash.

## Run it in the cloud

[`deploy/scale.sh`](deploy/scale.sh) runs a job on two DigitalOcean
droplets. One holds the space, and the other runs the workers, each in its
own cgroup with one CPU. You need `doctl`, a DigitalOcean API token, and
the ssh key named in the script, both in the account and in `~/.ssh`.

    export DIGITALOCEAN_TOKEN=...
    apps/queens/deploy/scale.sh                # 18-queens with 1, 2, 4, 8 and 16 workers
    apps/queens/deploy/scale.sh -n 17 1 16     # 17-queens with 1 and 16 workers

The script destroys both droplets when it exits.
[`deploy/README.md`](deploy/README.md) gives the droplet sizes and the
cost.

### Results

18-queens at depth 3 is 3,420 tasks. The space ran on a `c-2` droplet.
The workers ran on a `c-32` droplet, on every second CPU. Sixteen workers
counted 18-queens 14.4 times faster than one.

| workers | wall | speedup over one worker | efficiency |
|---|---|---|---|
| 1 | 494.7 s | 1.00 | 100% |
| 2 | 248.7 s | 1.99 | 99% |
| 4 | 124.0 s | 3.99 | 100% |
| 8 | 63.8 s | 7.75 | 97% |
| 16 | 34.4 s | 14.40 | 90% |
