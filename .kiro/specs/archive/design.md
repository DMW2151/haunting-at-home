# Design Document

## Overview

One binary has three modes. `-store` serves the years of the Collection
from a volume. `-serve` holds the space under its policy and runs the
Coordinator. `-join` runs a Worker. `deploy/` runs everything on one DOKS
cluster in nyc2. The cluster runs the Store, the Coordinator, llama-server
on GPU nodes and on one CPU node, and a StatefulSet of Workers for each,
with a token for each Worker. It also
runs Prometheus, Grafana and Traefik. Traefik serves everything at `domain`
over HTTPS, with a certificate from Let's Encrypt.

## Architecture

    Hugging Face → Store → Coordinator (space + policy) ← MCP ← Workers → llama-server
                                  ↑                 ← MCP ← agents, as guests
                                  └→ /stories, /metrics, the view

The Store gets each year once and keeps only its Stories, as gzipped JSON
lines. The Coordinator streams a year from the Store one chunk at a time,
so a year with hundreds of thousands of articles never sits in memory.

## Components and Interfaces

- `collection` holds a name, a title, a URL and its years. `newsWire` is
  the one the Archive reads, and `newswire` parses its year files.
- `cached(ctx, dir, c, y)` returns the path of the Stories of year y of c.
  It gets and converts the year once. `store(dir, c)` serves the Stories
  at `/newswire/<year>.jsonl.gz`.
- `archive.run` replays the Collection. `replay` reads a year in chunks of
  `-chunk` Stories, 5000 by default. `decide` runs one `chunk` as a job, and
  its `Decided` hook keeps each Find at once.
- `newPolicy()` in `policy.go` makes the Roles guest and coordinator. A
  guest's leases last at most a minute. `grant` reads the `-tokens` file,
  where each line is a SHA-256, a name and a Role.
- A Worker's `model.judge` asks llama-server's `/v1/systemone` one
  yes-or-no question. It answers 1 if the probability of yes is at least a
  half. It gives each call `-timeout`, 90 s by default. It retries a
  failed call and waits while llama-server restarts.
- `/stories` and `/stories.json` serve the Finds beside the space.

## Data Models

- A Story is `{date, papers, paper, text}`.
- A Find holds the Story, its Collection, year, job and ID, its decided
  output p and its votes. found.jsonl holds one Find a line.
- The data directory holds markers. `<job>.done` marks a chunk, and
  `<collection>-<year>.done` marks a year.
- The tokens come from a Kubernetes Secret, one a line, as
  `<sha-256 in hex> <name> <role>`.

## Deployment

- One `terraform apply` creates the cluster and the registry, builds and
  pushes the image, and starts every pod. It does not wait for the pods.
  The image's tag is a hash of the build's inputs, so an unchanged checkout
  builds nothing.
- The Kubernetes and Helm providers are configured from the cluster. So a
  change that replaces the cluster, such as a new node size or region,
  needs a destroy and then an apply.
- The cluster stays on Kubernetes 1.35, because before 1.37 DOKS runs the
  NVIDIA device plugin by default. DOKS taints the GPU nodes, and only
  llama-server tolerates the taint. With no GPUs there is no GPU pool.
- One llama-server runs on each GPU node, with a slot for each Worker. A
  slot holds the longest Story and the question. The model reads a Story
  in one forward pass and writes nothing, so a large batch lets one pass
  read many slots. Its pod holds the node's only GPU, so a new pod starts
  only after the old one stops.
- With `cpu_workers` above 0, one CPU node runs a llama-server alone,
  with a slot for each of those Workers. The node is tainted, and only
  that llama-server tolerates the taint. It serves Q4_K_M, which fits the
  node. It may take minutes over a story, so its Workers wait 10 minutes.
  When no GPU is up, it keeps the replay moving for the price of a CPU
  node.
- Each set of Workers is a StatefulSet, so each pod finds its own token by its
  name. A token's holder joins as a guest under the token's name. The ops
  token belongs to the Coordinator.
- The Coordinator keeps its markers and found.jsonl on a volume, so a
  restart resumes. The Store keeps its years on another volume.
- Traefik serves everything at `domain` behind a load balancer. It streams
  replies unbuffered, as MCP needs. It gets its certificate from Let's
  Encrypt over plain HTTP, so the domain's A record must point at the load
  balancer first. Let's Encrypt checks 30 s after Traefik starts, once the
  pod takes traffic. Traefik keeps the certificate on a volume. It refuses
  a certificate store that others may read, and Kubernetes gives the
  volume's group write access, so an init container makes the store
  private.
- Prometheus scrapes the space, the nodes and kube-state-metrics, which
  turns on DigitalOcean's advanced metrics. Grafana shows the archive's
  dashboard and the cluster's, and anyone may view it. There is no
  metrics-server, because its chart makes RBAC objects that DOKS forbids
  deleting.

## Correctness Properties

### Property 1: The archive replays, keeps its finds and resumes

The test replays three years, one of them missing from the source. Each
chunk is one Story, decided under QUORUM(2, 1) by three Workers over MCP.
One Worker always votes the wrong way. The supernatural Stories are found
over that Worker's vote, in the space and in found.jsonl. No tasks of a job
remain. A second replay leaves one year and its first chunk not marked
done, as if the Archive had stopped there. It decides only that chunk
again, keeps nothing twice and gets no year twice. Test: `TestArchive`.

**Validates: Requirements 1.1, 1.2, 1.3, 2.1**

### Property 2: The Store gets each year once

A year is read from the source once, however often a client asks, and is
served as its Stories. A year that the source lacks has no Stories. Only
the years of the Collection are served. Test: `TestStore`.

**Validates: Requirements 3.1, 3.2**

### Property 3: The stories page

The Finds show newest first, with their text escaped. At most `?n=` Finds
show, and only those that contain `?q=` in any case. The same Finds are
served as JSON. Test: `TestStories`.

**Validates: Requirements 2.2**

### Property 4: The policy

A guest may read any tuple. A guest may join, take and answer only as
itself. The coordinator may do any operation. A token in the file names its
Caller. A file that does not parse is refused. Test: `TestPolicy`.

**Validates: Requirements 5.1, 5.2, 5.3**

## Testing Strategy

- `TestArchive` runs its Workers by calling `work` directly. `joined`,
  `workAt` and `model.judge`'s retries need a live llama-server, so no test
  runs them.

  **Not validated: Requirements 4.1, 4.2**
