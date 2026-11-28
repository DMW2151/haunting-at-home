# archive on DigitalOcean Kubernetes

One apply builds one cluster in nyc2, with CPU nodes. One more CPU node
runs the model slowly for three workers, so the replay advances at the
cost of a CPU node. `-var gpus=1` adds a GPU pool.

| What | Where |
|---|---|
| the store (`archive -store`), with a volume | `store:8080` |
| the space and coordinator (`archive -serve`), with a volume | `archive:7777` |
| llama-server, one on each GPU node | `llama:8080` |
| `workers` always-on workers (`archive -join`) | StatefulSet `worker` |
| llama-server on the CPU node, with Q4_K_M | `llama-cpu:8080` |
| `cpu_workers` workers that ask it | StatefulSet `worker-cpu` |
| Prometheus and Grafana | `/prometheus`, `/grafana` |
| Traefik, with a Let's Encrypt certificate for `domain` | `/`, `/mcp`, `/stories` |

    export DIGITALOCEAN_TOKEN=...       # needs Docker and doctl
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
- Most of the bill is the GPU. To stop judging and keep serving the finds,
  apply `-var gpus=0 -var workers=0 -var cpu_workers=0`.
- `ops_token` opens the view with `?token=...`.
- To decide the years again, apply
  `-replace=kubernetes_persistent_volume_claim_v1.state`.
- If your account already has a registry, pass
  `-var create_registry=false -var registry=<its name>`.
- To change the region or node size, run `terraform destroy` first.
