# Running queens on DigitalOcean Kubernetes

One pod holds the tuple space, serves it over MCP inside the cluster and runs
the coordinator. k worker pods, one per node, join the space and take tasks
until they get the pill. One `terraform apply` builds the cluster and the
registry. It also builds the image from this checkout, pushes it and runs the
job.

    export DIGITALOCEAN_TOKEN=...       # Docker must be running and doctl on PATH
    cd apps/queens/deploy
    terraform init
    terraform apply                     # returns when the count is in
    $(terraform output -raw logs)       # the count and the tasks per worker
    terraform apply -var run=2          # the same job again
    terraform apply -var n=17 -var depth=3
    terraform destroy

- The pool has `workers + 1` nodes of `node_size`. The default is 6 workers
  on c-4 nodes, which have 4 dedicated vCPUs each. Check DigitalOcean's
  pricing for the size you pick.
- The image's tag is a hash of the Go sources, go.mod, go.sum and the
  Dockerfile. An unchanged checkout builds and pushes nothing.
- The jobs are replaced, and the job runs again, when the image, `n`,
  `depth`, `workers` or `run` changes.
- An account has at most one registry. If yours has one, pass
  `-var create_registry=false -var registry=<its name>`.
- To show that a crashed worker loses no work, delete a worker pod while
  the job runs. Its tasks return when their 30 s leases expire, and the Job
  starts a replacement pod.

      KUBECONFIG=.kubeconfig kubectl -n swarm delete $(KUBECONFIG=.kubeconfig kubectl -n swarm get pod -l app=worker -o name | head -1)

The Kubernetes provider is configured from the cluster in the same apply.
That works for creating, rerunning, resizing and destroying. A plan that
replaces the cluster fails, because the provider's settings are unknown
then. A new region, version or node size replaces the cluster. In that case,
apply `-target=digitalocean_kubernetes_cluster.swarm` first, and then apply.

The space has no authentication, so it is only a ClusterIP Service. Do not
expose it outside the cluster. Terraform's state holds the credentials of the
cluster and the registry. git ignores the state and .kubeconfig.
