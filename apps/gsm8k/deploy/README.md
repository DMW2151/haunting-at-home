# gsm8k on DigitalOcean Kubernetes

One pod serves the space inside the cluster and grades the eval. Each GPU
node runs Ollama beside `workers_per_gpu` workers. One apply builds the
cluster, the registry and the image, and runs the eval to completion.

## What it creates

| What | Default |
|---|---|
| DOKS cluster | `swarm-gsm8k` in `nyc2`, Kubernetes 1.35 |
| CPU node | 1 × `s-2vcpu-4gb`, which runs the space |
| GPU nodes | 1 × `gpu-h100x1-80gb` |
| workers | 32 on the GPU node |
| registry | `swarm-kiroween`, starter tier, free |
| eval | first 200 problems, `smollm2:1.7b`, QUORUM(2, 1) |

## Cost

The GPU node is almost all of the bill. GPU Droplets bill by the hour, so
destroy the cluster as soon as the eval is graded. Check the current
[GPU Droplet pricing](https://www.digitalocean.com/pricing/gpu-droplets)
before an apply. The CPU node is $0.02679 an hour. The starter registry is
free. The eval runs again, and bills again, when the image, `model`,
`problems`, `n`, `m`, `gpus`, `workers_per_gpu` or `run` changes.

## Run it

You need Docker, `doctl` and a DigitalOcean API token.

    export DIGITALOCEAN_TOKEN=...
    cd apps/gsm8k/deploy
    terraform init
    terraform apply                     # returns when the eval is graded
    $(terraform output -raw logs)       # the score and each pod's answers
    terraform destroy                   # GPU nodes bill by the hour

`./sweep.sh [model...]` runs the farm and QUORUM(2, 1) for each model and
keeps each score in `runs/`. Run it again to resume after a failure.

- The default is one H100 in `nyc2` with 32 workers. A smaller GPU is
  enough for small models:
  `-var region=tor1 -var gpu_size=gpu-4000adax1-20gb`.
- QUORUM(n, m) needs at least n + m workers.
- If your account already has a registry, pass
  `-var create_registry=false -var registry=<its name>`.
- To change the region or node size, apply
  `-target=digitalocean_kubernetes_cluster.swarm` first.
- `terraform destroy` removes the cluster and every node. Do it after
  every run.
