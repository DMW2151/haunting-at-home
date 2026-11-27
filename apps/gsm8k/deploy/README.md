# Running gsm8k on DigitalOcean Kubernetes

One pod holds the tuple space, serves it over MCP inside the cluster and runs
the coordinator, which grades the eval. Each GPU node runs one worker pod.
That pod runs Ollama on the GPU beside `workers_per_gpu` workers that join
the space. One `terraform apply` builds the cluster, its GPU pool and the
registry. It also builds the image from this checkout, pushes it and runs the
eval.

    export DIGITALOCEAN_TOKEN=...       # Docker must be running and doctl on PATH
    cd apps/gsm8k/deploy
    terraform init
    terraform apply                     # returns when the eval is graded
    $(terraform output -raw logs)       # the score and each pod's answers
    terraform destroy                   # GPU nodes bill by the hour

`./sweep.sh [model...]` runs the farm and QUORUM(2, 1) for each model. It
runs one apply for each on the same cluster and keeps each score in `runs/`.
After a failure, run it again to resume. Destroy the cluster when the sweep
finishes.

- The cluster is in nyc2. It has one CPU node of `cpu_size` and `gpus`
  nodes of `gpu_size`. The default is one H100, with 32 workers asking its
  Ollama in parallel, which uses about 26 GB of its 80 GB. An H100 is far
  more than a 1.7B model needs. In tor1, `-var region=tor1 -var
  gpu_size=gpu-4000adax1-20gb` costs about a sixth as much. Run `doctl
  kubernetes options sizes` to see the sizes DOKS offers, and destroy the
  cluster when you are done.
- QUORUM(n, m) needs at least n + m workers. There are `gpus *
  workers_per_gpu` workers.
- The image's tag is a hash of the Go sources, the data, go.mod, go.sum and
  the Dockerfile. An unchanged checkout builds and pushes nothing.
- The jobs are replaced, and the eval runs again, when the image, `model`,
  `problems`, `n`, `m`, `gpus`, `workers_per_gpu` or `run` changes.
- An account has at most one registry, and queens' deploy uses the same
  name. If yours has one, pass `-var create_registry=false -var
  registry=<its name>`.

The Kubernetes provider is configured from the cluster in the same apply. A
plan that replaces the cluster fails. A new region, version or node size
replaces the cluster. In that case, apply
`-target=digitalocean_kubernetes_cluster.swarm` first.
