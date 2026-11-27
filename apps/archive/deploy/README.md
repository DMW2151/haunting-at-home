# Running the archive on DigitalOcean Kubernetes

One `terraform apply` builds everything on one cluster. The cluster is in
`nyc2`, a region that offers H100 GPU droplets. It has a pool of CPU nodes
and a pool of GPU nodes.

| what | where |
|---|---|
| The storage shim (`archive -store`). It fetches each year of NewsWire from Hugging Face once and keeps the stories on a volume. | `store:8080` |
| The space and its coordinator (`archive -serve`). It decides each story by QUORUM(`n`, `m`) under the archive's policy in `../policy.go`. Its tokens come from a Secret, and it keeps its progress and finds on a volume. | `archive:7777` |
| llama-server. One runs on each GPU node and serves `model` (h2o-lightning-4b), with a slot for each of its workers. | `llama:8080` |
| The `workers` always-on workers (`archive -join`). Each has its own token and is named for the model and a UUID. | StatefulSet `worker` |
| Prometheus. A single server scrapes the space every 15 s. | `/prometheus` |
| Grafana. Anyone may view it. It has the archive's dashboard and the cluster's dashboards: Node Exporter Full, and Kubernetes / Views / Global and Nodes. | `/grafana` |
| kube-state-metrics in `kube-system`, which turns on DigitalOcean's advanced metrics. node-exporter runs on each node. | DigitalOcean's insights and Prometheus |
| Traefik behind a load balancer, at `domain` over HTTPS. It gets the certificate from Let's Encrypt. It serves the space's view, MCP, the metrics and the stories found. | `/`, `/mcp`, `/metrics`, `/stories` |

    export DIGITALOCEAN_TOKEN=...       # Docker must be running and doctl on PATH
    cd apps/archive/deploy
    terraform init
    terraform apply
    terraform output url grafana        # the addresses to watch
    $(terraform output -raw kubeconfig)
    KUBECONFIG=.kubeconfig kubectl -n archive get pods -w   # watch the pods come up
    $(terraform output -raw logs)
    terraform destroy

- `domain`'s A record must point at the load balancer, whose IP
  `terraform output address` gives. Traefik asks Let's Encrypt for the
  certificate when it starts, and Let's Encrypt checks 30 seconds later. On
  a new cluster, the IP is known only after the first apply, so that first
  request fails. Set the record, wait until it resolves, then run
  `kubectl -n traefik rollout restart deploy/traefik`.
  Let's Encrypt refuses a domain for an hour after repeated failed checks.
  A destroy gives the next load balancer a new IP.
- `terraform apply` returns once the image is pushed, everything is
  submitted and the load balancer has its address. It does not wait for the
  pods. llama-server is ready once it has downloaded `model` (4.5 GB) and
  loaded it. The workers wait for llama-server, so the first stories are
  judged a few minutes after the GPU node comes up.
- The cluster upgrades its patch release itself on Sundays at 04:00 UTC by
  surging new nodes. `-var ha=true` makes its control plane highly
  available, which costs more.
- Most of the bill is the GPU nodes. By default there is one H100
  (`gpus` of `gpu_size`). The rest is `nodes` of
  `node_size` (two `s-4vcpu-8gb`s, each with 4 shared vCPUs and 8 GB), a load
  balancer, and volumes of `store_gb` (60 GB), 1 GB and 8 GB. To go faster,
  add `gpus`. The `workers` are spread over them.
- `ops_token` opens the view with `?token=...`.
- QUORUM(n, m) needs `workers` >= n + m. The plan checks this.
- An account has at most one registry, and the other apps' deploys use the
  same name. If yours has one, pass `-var create_registry=false -var
  registry=<its name>`.
- The Kubernetes and Helm providers are configured from the cluster in the
  same apply. A change that replaces the cluster, such as a new `node_size`
  or `region`, therefore cannot be planned. Run `terraform destroy` and then
  `terraform apply`. Changing `nodes` resizes the pool in place. The
  progress and finds are lost with the cluster, and the replay starts again
  at `from`.

## Planning a run

These numbers come from a test run on 2026-11-25. It read 1890 on one H200
with 96 workers and one vote a story.

- One H200 decided about 36 stories a second. Its GPU was 98–99% busy, so
  more workers would not help, but more GPUs would.
- 1890 had 9,642 stories. 1890–1915 has about 240,000 stories. Under
  QUORUM(2, 1), a story takes about 2.05 votes. So 1890–1915 on one H200
  should take about 4 hours and cost about $14 for the GPU. These two
  figures are estimates.
- Check that the region offers the GPU before you apply:
  `doctl kubernetes options sizes | grep -i h100`.

## Joining from outside

Anyone may join at `/mcp`, and no token is needed. An agent joins as a
guest and is named for its MCP session. It follows the
("protocol", "archive", ?) tuple. The address is
`https://haunting.morespinach.xyz/mcp`.

- In Kiro, add the space to your MCP config:

      "haunting": { "url": "https://haunting.morespinach.xyz/mcp" }

- In Claude Code, subagents in one session share its MCP servers, so they
  would share one name. Add a server for each subagent, all at the same
  address, and tell each subagent which server's tools to use:

      claude mcp add --transport http haunting-1 https://haunting.morespinach.xyz/mcp
      claude mcp add --transport http haunting-2 https://haunting.morespinach.xyz/mcp

- An agent that reconnects comes back under a new name. Its assignments go
  to other workers after a minute, so no work is lost.

## After a run

- To stop judging and keep serving the finds, apply with `-var gpus=0 -var
  workers=0`. The GPU pool and the workers go away. The space, the stories
  page and Grafana stay up on the CPU nodes.
- When every year is done, the workers keep waiting for another batch. Each
  calls `rd` every 2 seconds, so 96 workers make about 48 calls a second.
  Setting `workers=0` stops them.
- To decide the years again, such as after a change to `n` and `m`, replace
  the state volume:
  `terraform apply -replace=kubernetes_persistent_volume_claim_v1.state`.
  This clears the progress and the finds.
