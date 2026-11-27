# queens on DigitalOcean Kubernetes

One pod serves the space inside the cluster and runs the coordinator. Each
node runs one worker pod, which takes tasks until it reads the poison pill.
One apply builds the cluster, the registry and the image, and runs the job.

    export DIGITALOCEAN_TOKEN=...       # needs Docker and doctl
    cd apps/queens/deploy
    terraform init
    terraform apply                     # returns when the count is in
    $(terraform output -raw logs)       # the count and the tasks per worker
    terraform apply -var n=17 -var depth=3
    terraform destroy

- The default is 6 workers on c-4 nodes, plus one node for the space.
- The job runs again when the image, `n`, `depth`, `workers` or `run`
  changes. `-var run=2` reruns it as is.
- If your account already has a registry, pass
  `-var create_registry=false -var registry=<its name>`.
- To see a crash lose no work, delete a worker pod while the job runs. Its
  tasks return to the space when their 30 s leases expire.
- To change the region or node size, apply
  `-target=digitalocean_kubernetes_cluster.swarm` first.

The space has no authentication, so it is reachable only inside the
cluster.
