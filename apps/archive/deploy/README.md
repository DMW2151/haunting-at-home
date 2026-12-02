# archive on DigitalOcean Kubernetes

One apply builds one DOKS cluster in `nyc2`, a container registry, and the
image. A pool of two CPU nodes runs the store, the space, the
coordinator, the workers, Prometheus and Grafana. A third CPU node runs the
model slowly for three workers, so the replay advances with no GPU. `-var gpus=1`
adds a GPU pool for fast judging. Traefik serves the archive over HTTPS.

## What it creates

| What | Where or default |
|---|---|
| the store (`archive -store`), with a 60 GiB volume | `store:8080` |
| the space and coordinator (`archive -serve`), with a 1 GiB volume | `archive:7777` |
| llama-server, one on each GPU node | `llama:8080` |
| `workers` always-on workers (`archive -join`), 96 by default | StatefulSet `worker` |
| llama-server on the CPU node, with Q4_K_M | `llama-cpu:8080` |
| `cpu_workers` workers that ask it, 3 by default | StatefulSet `worker-cpu` |
| Prometheus and Grafana | `/prometheus`, `/grafana` |
| Traefik, with a Let's Encrypt certificate for `domain` | `/`, `/mcp`, `/stories` |

The default cluster has three `s-4vcpu-8gb` CPU nodes and no GPU. The
default replay is 1890 to 1965. NewsWire covers 1878 to 1977. Set
`-var from=1878 -var to=1977` to replay all of it.

## Cost

The GPU is most of the bill when `gpus` is above 0. GPU Droplets bill by
the hour. Check the [GPU Droplet
pricing](https://www.digitalocean.com/pricing/gpu-droplets) before an
apply. Without a GPU, the default CPU nodes are $0.07143 an hour each, so
three nodes are about $0.21 an hour, or about $154 a month. The two block
volumes add a smaller amount. To stop judging and keep serving the finds,
apply `-var gpus=0 -var workers=0 -var cpu_workers=0`. To stop the bill,
destroy the cluster.

## Run it

You need Docker, `doctl` and a DigitalOcean API token.

    export DIGITALOCEAN_TOKEN=...
    cd apps/archive/deploy
    terraform init
    terraform apply
    terraform output url
    terraform output grafana
    $(terraform output -raw kubeconfig)
    $(terraform output -raw logs)
    terraform destroy

- Point `domain`'s A record at `terraform output address`. On a new
  cluster, restart Traefik to get the certificate:
  `KUBECONFIG=.kubeconfig kubectl -n traefik rollout restart deploy/traefik`.
- With `-var gpus=1`, the first stories are judged a few minutes after the
  GPU node is up, once llama-server has loaded the model.
- `ops_token` opens the view with `?token=...`.
- To decide the years again, apply
  `-replace=kubernetes_persistent_volume_claim_v1.state`.
- If your account already has a registry, pass
  `-var create_registry=false -var registry=<its name>`.
- To change the region or node size, run `terraform destroy` first.
- `terraform destroy` removes the cluster, its nodes and its volumes. The
  finds on the state volume go with it. Copy `found.jsonl` first if you
  need it.
