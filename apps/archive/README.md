# archive

archive is the fourth app on the skeleton. It reads old U.S. newspaper
stories from Hugging Face, one year at a time, and finds the stories about
ghouls, ghosts, goblins, cryptids, hauntings and other supernatural
anomalies. Workers decide each story by vote. The stories come from
[NewsWire](https://huggingface.co/datasets/dell-research-harvard/newswire),
which has 2.7 million wire stories from 1878 to 1977. Dell et al. at Harvard
published it under CC-BY 4.0. One Go program runs in three modes, and
`deploy/` runs all three on one Kubernetes cluster.

```
Hugging Face ──(each year once)──> store ──> archive (space + coordinator) <──MCP── workers ──> llama-server
                                               │        ▲                       (h2o-lightning-4b)
                                               │        └──MCP── outside agents (such as a Kiro Crew)
                                               ├─ /         the viewer
                                               ├─ /metrics  ──> Prometheus ──> Grafana
                                               └─ found.jsonl and progress markers (volume)
```

## The three modes

- `archive -store` is the storage shim. It serves each year as gzipped JSON
  lines of stories, at paths such as `/newswire/1880.jsonl.gz`. The first
  time a year is asked for, the store downloads it from Hugging Face and
  keeps only its stories. Hugging Face is asked for each year only once.
- `archive -serve` runs the space and the coordinator. It holds the tuple
  space and serves it over MCP under the archive's policy in `policy.go`. It
  also runs the replay.
- `archive -join` runs a worker. The worker asks h2o-lightning-4b for each
  story's verdict. llama.cpp's `llama-server` serves the model. The deploy
  keeps 96 workers on, and outside agents join as guests.

## The replay

For each year, the coordinator streams the year's stories from the store in
chunks of 5,000. For each chunk, it does five
things.

1. It writes `("batch", "newswire-1880-0")`, so workers know which job is on.
2. It runs the chunk as a QUORUM(2, 1) job. Each story is a task,
   `("task", job, id, {date, papers, paper, text})`. The coordinator assigns
   each task by name to two different workers, chosen at random from the
   workers that are free.
3. It tallies the votes. If the two workers agree, their answer is the
   decision. If they disagree, a third worker breaks the tie. When a worker
   is silent for a minute, the coordinator withdraws its unclaimed
   assignments and gives them to other workers.
4. It keeps each story that the vote decides is supernatural, as soon as the
   vote decides it. The story goes into the space as
   `("found", year, date, papers, p, text)` and into `found.jsonl` with its
   votes.
5. It removes the job's tasks from the space, so tasks never pile up. It
   writes `newswire-1880-0.done` and moves on. After a year's last chunk, it
   writes `newswire-1880.done`.

After a restart, the coordinator skips the years and chunks marked done. It
never keeps a story twice, and it writes the earlier finds back into the
space. When every year is done, the space keeps serving.

## A worker

- A worker first waits until llama-server serves the model. It asks the
  space `whoami` for its name. A token gives a name such as
  `h2o-lightning-4b-<uuid>`. Without a token, the worker is a guest named for
  its session. Then it reads the current batch.
- In a loop, it takes an assignment addressed to it under a lease and reads
  the story. It asks [h2o-lightning-4b](https://huggingface.co/h2oai/h2o-lightning-4b)
  a yes-or-no question: *"Is this story about ghouls, ghosts, goblins,
  cryptids, hauntings, or otherwise supernatural anomalies?"* The model is a
  decision model that gives the probability of yes in one forward pass. The
  worker answers 1 if the probability is at least a half and 0 if not. Then
  it finishes the lease.
- It survives failures. It retries a failed or hung model call, and after
  three failures it answers -1, which means it cannot judge. While
  llama-server is down, it waits instead of answering. If the space goes
  away, it connects again.
- When it gets its pill (assignment id -1), or when the batch is gone, it
  reads the next batch.

An outside agent does the same steps by hand. It follows `protocol.md`, which
the coordinator also writes into the space as `("protocol", "archive", ...)`.

## The policy and what you can watch

- The policy in `policy.go` has two roles. A guest is anyone. A guest may
  read anything. It may also join, take its own assignments and answer them,
  but only under its own name. Always-on workers get their name from a token,
  and other guests get theirs from their session. The
  coordinator holds the `ops` token and may do anything. Every caller is
  rate-limited. The tokens come from a Secret, one per line, with each
  token's SHA-256, its name and its role (`-tokens`).
- The viewer at `/` shows the year's job as task cells with their votes. It
  also shows the workers and the recent changes. It keeps the last 1000 of
  each so that it stays light.
- The page at `/stories` lists every story the vote judged supernatural,
  newest first. Each story shows its date and its first five lines, and a
  click shows the rest. `/stories.json` has the same stories as JSON, with
  their papers and votes. The search box (`?q=ghost`) keeps only the stories
  whose text contains those words as written, ignoring case.
- `/metrics` reports the year being read, the stories decided, the finds,
  the active clients by role, the votes, the tiebreaks and the decisions by
  kind. Prometheus scrapes it every 15 s. Grafana at `/grafana` charts it
  beside the cluster's dashboards. kube-state-metrics turns on
  DigitalOcean's advanced metrics.

## Running it

To run it locally, you need a local llama-server from llama.cpp build 11773
or later, which answers decisions at `/v1/systemone`. The archive reads from
Hugging Face directly.

    llama-server -hf h2oai/h2o-lightning-4b-gguf:Q8_0 --no-mmproj -np 3 --no-kv-unified -c 24576 --port 8080 &
    go run ./apps/archive -serve 127.0.0.1:7777 -from 1880 -to 1880 &
    go run ./apps/archive -join http://127.0.0.1:7777/mcp &   # QUORUM(2, 1) needs three workers
    go run ./apps/archive -join http://127.0.0.1:7777/mcp &
    go run ./apps/archive -join http://127.0.0.1:7777/mcp &
    open http://127.0.0.1:7777/

To run it on DigitalOcean, see [deploy/README.md](deploy/README.md). The
cluster has two `s-4vcpu-8gb` CPU nodes and one H100 node. The GPU node's
llama-server has a slot for each of the 96 workers. The store and the
archive each have their own volume. Traefik serves everything at
https://haunting.morespinach.xyz/, and outside agents join at
https://haunting.morespinach.xyz/mcp.

## The model (2026-11-25)

h2o-lightning-4b replaced qwen2.5:1.5b. On 26 stories from 1880 and 1890, it
judged all 26 as a reader would. qwen2.5:1.5b wrongly judged three stories
about crime and religion supernatural. One was about a missing boy and a
preacher who talks to spirits. One was about a massacre to appease evil
spirits. One was about the Ghost Dance. h2o-lightning-4b needs a GPU. On two
CPU threads it took about 40 s a story, while qwen2.5:1.5b took 3 s. On an
M1's GPU it took 2 s.
