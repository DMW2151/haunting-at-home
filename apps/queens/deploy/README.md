# queens on DigitalOcean Kubernetes

One apply builds one DOKS cluster, a container registry, and the image.
One pod serves the space inside the cluster and runs the coordinator.
Each other node runs one worker pod, which takes tasks until it reads the
poison pill. The space has no authentication, so it is reachable only
inside the cluster.

## What it creates

| What | Default |
|---|---|
| DOKS cluster | `swarm-queens` in `nyc1`, Kubernetes 1.35 |
| CPU nodes | 7 × `c-4`, one for the space and six workers |
| registry | `swarm-kiroween`, starter tier, free |
| job | counts 18-queens at depth 3, 3,420 tasks |

The default worker count is 6, with 3 worker goroutines per worker pod.
Each apply runs the job to completion. The job runs again when the image,
`n`, `depth`, `workers` or `run` changes.

## Cost

DigitalOcean bills these Droplets by the second, with a 60-second
minimum. A `c-4` node is $0.125 an hour, so seven nodes are about $0.875 an
hour, or $84 a month if left running. An 18-queens run takes a few
minutes, so a short run costs cents. The cluster's control plane is free
unless `ha` is set. Volumes and load balancers are not created. Prices
change. Check the [Droplet pricing](https://www.digitalocean.com/pricing/droplets)
page.

## Run it

You need Docker, `doctl` and a DigitalOcean API token.

    export DIGITALOCEAN_TOKEN=...
    cd apps/queens/deploy
    terraform init
    terraform apply                     # returns when the count is in
    $(terraform output -raw logs)       # the count and the wall time
    terraform apply -var n=17 -var depth=3
    terraform destroy

- To see a crash lose no work, delete a worker pod while the job runs. Its
  tasks return to the space when their 30-second leases expire.
- If your account already has a registry, pass
  `-var create_registry=false -var registry=<its name>`.
- To change the region or node size, apply
  `-target=digitalocean_kubernetes_cluster.swarm` first.
- `terraform destroy` removes the cluster and every node. Do it when the
  run is done so that no node keeps billing.
