# gsm8k on DigitalOcean Kubernetes

One pod serves the space inside the cluster and grades the eval. Each GPU
node runs Ollama beside `workers_per_gpu` workers. One apply builds the
cluster, the registry and the image, and runs the eval.

    export DIGITALOCEAN_TOKEN=...       # needs Docker and doctl
    cd apps/gsm8k/deploy
    terraform init
    terraform apply                     # returns when the eval is graded
    $(terraform output -raw logs)       # the score and each pod's answers
    terraform destroy                   # GPU nodes bill by the hour

`./sweep.sh [model...]` runs the farm and QUORUM(2, 1) for each model and
keeps each score in `runs/`. Run it again to resume after a failure.

- The default is one H100 in nyc2 with 32 workers. A smaller GPU is enough
  for small models: `-var region=tor1 -var gpu_size=gpu-4000adax1-20gb`.
- QUORUM(n, m) needs at least n + m workers.
- The eval runs again when the image, `model`, `problems`, `n`, `m`,
  `gpus`, `workers_per_gpu` or `run` changes.
- If your account already has a registry, pass
  `-var create_registry=false -var registry=<its name>`.
- To change the region or node size, apply
  `-target=digitalocean_kubernetes_cluster.swarm` first.
