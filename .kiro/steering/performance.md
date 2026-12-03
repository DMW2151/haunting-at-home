---
inclusion: auto
name: performance
description: How to benchmark and profile the space, and what to trust. Use when asked about speed, benchmarks, profiles or a regression, or when changing a hot path.
---

# Performance

Every command is in the `Makefile`. Results go to `.perf/<label>/`.

    make bench LABEL=base [RUN=regex]           # -count=6, to .perf/base/bench.txt
    make compare OLD=base NEW=after             # benchstat; trust a delta only at p < 0.05
    make prof LABEL=x PKG=./tuplespace RUN=re   # CPU and heap profiles, separate runs

## Baselines

Apple M1, 8 cores, Go 1.27, median of 3 runs.

| Benchmark | What it measures | Time |
|---|---|---:|
| `BenchmarkOut/simple`, `/nested` | store a tuple | 1.29 µs, 3.00 µs |
| `BenchmarkRd/scan=1`, `=8192` | read the first match, or past 8,192 others | 0.40 µs, 86 µs |
| `BenchmarkTakeFinish/scan=1`, `=8192` | take and finish, the cycle of a worker | 2.24 µs, 86 µs |
| `BenchmarkRenew/leases=1`, `=65536` | renew one lease among n | 110 ns, 437 ns |
| `BenchmarkParallelPipeline` | out and in on 8 goroutines | 1.15 µs |
| `BenchmarkAllows` | judge a call by a policy | 2.53 µs |

`BenchmarkThroughput` in `client` measures the operations per second of n
clients. Each client writes a tuple and takes it back. The raw clients call the space in process.
Over MCP, each client has its own session to a server on localhost.

| clients | raw | over MCP |
|---:|---:|---:|
| 1 | 928k | 7.4k |
| 4 | 1.72M | 16.8k |
| 16 | 1.26M | 18.7k |
| 64 | 961k | 17.9k |

Over MCP, HTTP and JSON set the rate.

## Reading a profile

Use `go tool pprof -top`, then `-top -cum`, then `-peek 'regex'` for
callers and callees, then `-list 'regex'` for lines. The test binary is in
`.perf/<label>/`. Use `-sample_index=alloc_space` for the heap, and
`-diff_base` to compare.

## What to trust

- Take CPU and heap profiles in separate runs, because `-memprofilerate`
  changes the CPU profile.
- On darwin, a large `runtime.kevent` under `startTheWorldWithSema` and
  scheduler `usleep` are artifacts. Run again with `GOGC=off` before you
  blame GC.
- Parallel and served benchmarks are noisy on a laptop. Build both
  versions with `go test -c`, run them interleaved, and compare all runs
  with benchstat.
- One run that changes by ±5% is noise. Use `make compare`, and trust only
  a delta at p < 0.05.

## A change to a hot path

1. `make bench LABEL=before`.
2. Make the change. It must keep every guarantee. Say why the new code
   equals the old, and prove it with a property or a `Check` invariant.
3. `make bench LABEL=after`, then `make compare OLD=before NEW=after`.
4. If a benchmark is slower by more than 10%, profile it with `make prof`.
5. Revert the change unless it is faster at p < 0.05.
6. `make full`.

`make full` runs each benchmark once (`-benchtime=1x`) to catch a failure
or a panic. It does not compare numbers.
