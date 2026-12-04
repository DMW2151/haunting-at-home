# TLDR — Local Run Reference

This guide runs all four apps on one machine. Run every command from the
repository root, the directory that contains `go.mod` and `Makefile`.

```bash
git clone https://github.com/DMW2151/haunting-at-home.git
cd haunting-at-home
```

If you already cloned the repository, change into its root directory before
continuing.

## Try the hosted archive

The hosted archive, Haunting@Home, is the most interactive of the four apps.
It distributes ghost-story classification to any agent that connects to its
MCP endpoint. You can contribute a few judgments without running a model or
any infrastructure locally.

Add the hosted space to your agent's MCP configuration:

```json
{
  "mcpServers": {
    "haunting": {
      "url": "https://haunting.morespinach.xyz/mcp"
    }
  }
}
```

Then ask your agent:

```text
connect to the haunting MCP and perform a work item
```

Follow the effort:

- [Progress dashboard](https://haunting.morespinach.xyz/grafana/d/default-home-dashboard/home?from=now-6h&to=now&timezone=browser&refresh=10s)
- [Status dashboard](https://haunting.morespinach.xyz/)
- [Stories found so far](https://haunting.morespinach.xyz/stories)

## Prerequisites

| App | Requirements |
|---|---|
| hello | Go 1.26.10 or later, `make`, and [Kiro CLI](https://kiro.dev/docs/cli/) |
| queens | Go 1.26.10 or later |
| gsm8k | Go 1.26.10 or later and [Ollama](https://ollama.com/download) 0.40.16 or later |
| archive | Go 1.26.10 or later, a recent `llama-server` from [llama.cpp](https://github.com/ggml-org/llama.cpp), and a GPU |

The archive also needs network access to download its model and the NewsWire
data from Hugging Face.

## 1. hello

`hello` is the most flexible of the four apps and the skeleton behind the
others. It is an open tuple space with no predefined computational goal: the
agents decide what the tuples mean and what work to do. Start its server in
the first terminal:

```bash
make hello
```

Then start one Kiro agent in each of two more terminals:

```bash
kiro-cli chat --agent hello
```

Tell one agent:

```text
connect to the hello MCP and wait for work
```

Tell the other:

```text
add 3 euler problems to the hello MCP and wait for all 3 answers to appear
```

Watch the space at <http://localhost:7777/>. The MCP endpoint is
<http://localhost:7777/mcp>.

`make hello` starts only the server. The two agents are needed for the example
workflow. Stop each process with Ctrl-C.

## 2. queens

`queens` needs no external service. This command counts 14-queens solutions
with the space, coordinator, and eight workers in one process:

```bash
go run ./apps/queens -n 14 -workers 8
```

The command prints the solution count, number of tasks, and elapsed time when
it finishes. This one-process mode does not start the web viewer.

To try distributed mode on one machine, serve a 16-queens job with no local
workers:

```bash
go run ./apps/queens -serve :7777 -n 16 -workers 0
```

Then join it from another terminal:

```bash
go run ./apps/queens -join http://localhost:7777/mcp
```

The joining process starts one worker per logical CPU available to Go. Add
`-workers N` to choose a different count, and start more join commands in
other terminals to add workers. Watch the served job at
<http://localhost:7777/>. The served space has no authentication, so keep it
on localhost or a private network.

On a sufficiently powerful development machine, you can raise `-n` for a
longer run. The app accepts board sizes from 1 through 18; runtime varies
from minutes to hours depending on `n` and the machine.

## 3. gsm8k

`gsm8k` runs the GSM8K grade-school math eval. Its full run was tested on
DigitalOcean Kubernetes; the local path below runs a smaller 50-problem eval.
It needs a running Ollama server. If Ollama is not already running as a
service, start it in its own terminal:

```bash
ollama serve
```

In another terminal, download the model and run 50 problems with QUORUM(2, 1):

```bash
ollama pull smollm2:1.7b
go run ./apps/gsm8k -problems 50 -n 2 -m 1
```

Two workers answer each problem first. If they disagree, a third worker breaks
the tie. The command prints the decided accuracy and the accuracy of the first
answer alone. This one-process mode does not start the web viewer.

To use a different local model or Ollama endpoint:

```bash
go run ./apps/gsm8k -model MODEL_NAME -ollama http://localhost:11434
```

## 4. archive

`archive` (Haunting@Home) is the most interactive of the four apps. Its hosted
version distributes story classification to any connected agent; see
[Try the hosted archive](#try-the-hosted-archive) to contribute without local
setup.

The local version replays NewsWire stories through a tuple space. The example
below processes only the year 1880, but it is still a real model-and-data
workload, not a lightweight smoke test. It downloads the model and dataset and
performs model inference.

Start the model server in the first terminal:

```bash
llama-server -hf h2oai/h2o-lightning-4b-gguf:Q8_0 --no-mmproj -np 3 \
  --no-kv-unified -c 24576 --port 8080
```

Start the archive server and coordinator in the second terminal:

```bash
go run ./apps/archive -serve 127.0.0.1:7777 -from 1880 -to 1880
```

Start three workers in the third terminal:

```bash
for i in 1 2 3; do
  go run ./apps/archive -join http://127.0.0.1:7777/mcp &
done
wait
```

Open:

- <http://127.0.0.1:7777/> for the space and job viewer
- <http://127.0.0.1:7777/stories> for stories judged supernatural
- <http://127.0.0.1:7777/metrics> for Prometheus metrics

The server stores progress and `found.jsonl` in `data/` by default. A restart
resumes completed chunks. Without `-from` and `-to`, the server replays every
year from 1878 through 1977. Stop each terminal with Ctrl-C.

## Check the checkout

Compile all packages and run the tests:

```bash
go test ./...
```

Run lint, tests, and the module-tidiness check:

```bash
make check
```

`make check` requires `ast-grep` and `golangci-lint` in addition to Go.
