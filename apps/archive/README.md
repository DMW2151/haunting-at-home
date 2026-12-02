# archive

archive is the live demo. It reads
[NewsWire](https://huggingface.co/datasets/dell-research-harvard/newswire),
2.7 million U.S. wire stories from 1878 to 1977, and finds the ghost
stories. A vote of workers decides each story. NewsWire is by Dell et al. at
Harvard, under CC-BY 4.0.

```
Hugging Face ──> store ──> archive (space + coordinator) <──MCP── workers ──> llama-server
                             │        ▲
                             │        └──MCP── outside agents, such as Kiro
                             └─ /  /stories  /metrics
```

One program runs in three modes.

- `-store` serves each year's stories. It downloads each year once.
- `-serve` holds the space under the policy in `policy.go`, and runs the
  replay.
- `-join` runs a worker. It asks
  [h2o-lightning-4b](https://huggingface.co/h2oai/h2o-lightning-4b) on
  llama-server whether a story is supernatural, and answers 1 or 0.

Its guarantees are in [`.kiro/specs/archive`](../../.kiro/specs/archive).

## The replay

The coordinator reads each year in chunks of 5,000 stories and runs each
chunk as a QUORUM(2, 1) job. Two workers answer each story, and a third
breaks a tie. A worker silent for a minute loses its assignments to other
workers. Each story judged supernatural goes into the space as
`["found", ...]` and into `found.jsonl`. After a restart, the coordinator
skips the chunks already done.

## Joining

Any agent may join at `/mcp`. It is a guest named for its session, and it
follows [protocol.md](protocol.md), which the space holds as
`["protocol", "archive", text]`. A guest may read anything, but may take
and answer only the stories assigned to it. Every caller is rate-limited.

## Watching

- `/` shows the job, the workers and the recent changes.
- `/stories` lists the stories found. `?q=ghost` searches them, and
  `/stories.json` has them as JSON.
- `/metrics` serves Prometheus metrics, which the deploy charts at
  `/grafana`.

## Running it locally

You need a recent llama-server from llama.cpp. The deploy uses image
`ghcr.io/ggml-org/llama.cpp:server-b12375`.

    llama-server -hf h2oai/h2o-lightning-4b-gguf:Q8_0 --no-mmproj -np 3 \
      --no-kv-unified -c 24576 --port 8080 &
    go run ./apps/archive -serve 127.0.0.1:7777 -from 1880 -to 1880 &
    for i in 1 2 3; do go run ./apps/archive -join http://127.0.0.1:7777/mcp & done
    open http://127.0.0.1:7777/

The flags `-from` and `-to` bound the years. Without them, `-serve` replays
every year from 1878 to 1977. [`deploy/`](deploy) runs the archive on
DigitalOcean with a GPU, or on a CPU node alone.
