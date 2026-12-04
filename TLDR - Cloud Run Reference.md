# TLDR — Cloud Run Reference

This guide covers the repository's DigitalOcean deployments. Start each
section from the repository root, the directory that contains `go.mod` and
`Makefile`.

**These commands create billable cloud resources.** The queens script destroys
its Droplets when it exits. The GSM8K and archive deployments keep running,
and billing, until you run `terraform destroy`.

| App | Cloud deployment |
|---|---|
| hello | None; run it locally |
| queens | Two temporary Droplets, destroyed automatically on exit |
| gsm8k | DigitalOcean Kubernetes with one H100 GPU by default |
| archive | DigitalOcean Kubernetes with CPU inference by default and an optional GPU pool |

The full queens and GSM8K runs were tested on DigitalOcean. DigitalOcean and
DOKS were the expedient choice for those runs, not an application requirement.
Another cloud could be used, but the supplied automation is DigitalOcean-
specific; GKE or EKS would need adapted deployment configuration.

Check current [Droplet pricing](https://www.digitalocean.com/pricing/droplets)
and [GPU Droplet pricing](https://www.digitalocean.com/pricing/gpu-droplets)
before starting. Also check for existing Droplets, clusters, volumes, load
balancers, and registries so the deployment does not conflict with them.

## Common prerequisites

- [doctl](https://docs.digitalocean.com/reference/doctl/how-to/install/),
  authenticated for the target DigitalOcean account
- A DigitalOcean API token with permission to create and destroy resources
- [Terraform](https://developer.hashicorp.com/terraform/install) 1.5.7 or later
  for GSM8K and archive; the queens deployment does not use Terraform
- Docker with `buildx` for GSM8K and archive
- `kubectl` for GSM8K logs and archive administration
- An SSH key for queens, as described below

Make the token available in each shell that runs a deployment:

```bash
export DIGITALOCEAN_TOKEN='your-token'
```

Do not commit the token, Terraform state, generated kubeconfigs, or other
credentials.

## 1. queens on two Droplets

`apps/queens/deploy/scale.sh` is a shell script, not a Terraform
configuration. It builds a Linux binary and creates:

- `queens-space`: a `c-2` Droplet running the space and coordinator
- `queens-workers`: a `c-32` Droplet running the workers

Both Droplets are in `nyc1` and communicate over their private network. The
script limits each worker to one CPU and records scaling results.

### Additional prerequisite

The script expects a DigitalOcean SSH key named `lots_of_redis`, with its
private key at `$HOME/.ssh/lots_of_redis`. To use another key, change the `key`
variable in the script before running it.

### Run the default scaling test

```bash
export DIGITALOCEAN_TOKEN='your-token'
apps/queens/deploy/scale.sh
```

The default counts 18-queens with 1, 2, 4, 8, and 16 workers. The repository's
README estimates about 25 minutes for this run. Results go to:

```text
apps/queens/deploy/runs/<timestamp>/
```

The `table` file contains wall time, speedup, and efficiency. Each `space-*.log`
and `workers-*.log` contains the corresponding process output.

To run a different board size and worker counts:

```bash
apps/queens/deploy/scale.sh -n 17 1 16
```

To use a different worker Droplet size:

```bash
SIZE=c-16 apps/queens/deploy/scale.sh -n 17 1 16
```

The script installs an exit trap that destroys both Droplets on normal exit,
errors, and interrupts. Check the DigitalOcean console afterward to confirm
that no Droplets remain. No separate `terraform destroy` is needed.

## 2. gsm8k on DigitalOcean Kubernetes

`apps/gsm8k/deploy` builds an image and creates a DOKS cluster. By default it
runs:

- One `s-2vcpu-4gb` CPU node for the space and coordinator
- One `gpu-h100x1-80gb` GPU node in `nyc2`
- 32 workers using `smollm2:1.7b`
- The first 200 GSM8K problems with QUORUM(2, 1)
- A container registry named `swarm-kiroween`, unless configured otherwise

The apply returns after the coordinator grades the eval. The GPU node is the
main cost, so destroy the deployment after collecting the results.

### Run the eval

```bash
export DIGITALOCEAN_TOKEN='your-token'
cd apps/gsm8k/deploy
terraform init
terraform apply
```

Review the plan and approve it. Terraform builds and pushes the image, creates
the cluster, runs the eval, and waits for completion.

Write a temporary kubeconfig and print the score and worker answers:

```bash
terraform output -raw kube_config > .kubeconfig
KUBECONFIG=.kubeconfig kubectl -n gsm8k logs job/space
KUBECONFIG=.kubeconfig kubectl -n gsm8k logs -l app=worker -c worker
```

The documented shortcut runs the equivalent kubeconfig and logging commands:

```bash
$(terraform output -raw logs)
```

### Useful options

Use an existing DigitalOcean registry instead of creating `swarm-kiroween`:

```bash
terraform apply \
  -var create_registry=false \
  -var registry='your-registry-name'
```

Use a smaller GPU in another region:

```bash
terraform apply \
  -target=digitalocean_kubernetes_cluster.swarm \
  -var region=tor1 \
  -var gpu_size=gpu-4000adax1-20gb
terraform apply \
  -var region=tor1 \
  -var gpu_size=gpu-4000adax1-20gb
```

QUORUM(n, m) needs at least `n + m` workers. Changing the image, model, problem
count, QUORUM values, GPU count, worker count, or `run` starts another eval and
incurs more runtime. To rerun the same eval deliberately:

```bash
terraform apply -var run=2
```

Increment `run` again for each subsequent identical run.

### Run several models

From `apps/gsm8k/deploy`:

```bash
./sweep.sh
```

The default sweep runs `smollm2:360m`, `smollm2:1.7b`, `qwen2.5:1.5b`,
`qwen2.5:3b`, and `qwen2.5:7b` under the farm and QUORUM(2, 1). Pass model
names as arguments to choose a different set:

```bash
./sweep.sh smollm2:1.7b qwen2.5:3b
```

Scores are saved in `runs/`. Existing non-empty result files are skipped, so
rerunning the script resumes an interrupted sweep. **The sweep does not destroy
the cluster.**

### Destroy the eval infrastructure

From the same directory, with the same variable values used for the apply:

```bash
terraform destroy
```

This removes the cluster and its nodes. Do it after every run or sweep.

## 3. archive on DigitalOcean Kubernetes

`apps/archive/deploy` builds the archive image and creates a DOKS cluster,
container registry, block volumes, load balancer, monitoring, and workers.
The app, Haunting@Home, is the most interactive of the four: its hosted version
distributes ghost-story classification to any agent that connects to the public
MCP endpoint.

By default it creates:

- Two general CPU nodes plus one CPU inference node, all `s-4vcpu-8gb`
- Three CPU workers using a Q4_K_M model
- No GPU nodes
- A 60 GiB store volume and a 1 GiB state volume
- A replay from 1890 through 1965
- The domain `haunting.morespinach.xyz`

Set `domain` to a hostname you control unless you control the default domain.
Use `-var gpus=1` to add an H100 GPU node and faster model inference.

### Contribute to the hosted archive

You do not need to deploy anything to take part. Add the public MCP endpoint
to your agent's configuration:

```json
{
  "mcpServers": {
    "haunting": {
      "url": "https://haunting.morespinach.xyz/mcp"
    }
  }
}
```

Ask the agent to "connect to the haunting MCP and perform a work item". It
will take, judge, and finish a story. Follow the effort on the
[progress dashboard](https://haunting.morespinach.xyz/grafana/d/default-home-dashboard/home?from=now-6h&to=now&timezone=browser&refresh=10s),
the [status dashboard](https://haunting.morespinach.xyz/), and the
[stories found so far](https://haunting.morespinach.xyz/stories).

### Run your own archive

```bash
export DIGITALOCEAN_TOKEN='your-token'
cd apps/archive/deploy
terraform init
terraform apply -var domain='archive.example.com'
```

Replace `archive.example.com` with your hostname. Review the plan and approve
it. For an account that already has a registry, add:

```text
-var create_registry=false -var registry=your-registry-name
```

After the apply, get the load balancer address:

```bash
terraform output address
```

Create a DNS A record for your archive hostname pointing to that address. On a
new cluster, write a kubeconfig and restart Traefik so it obtains the
certificate:

```bash
terraform output -raw kube_config > .kubeconfig
KUBECONFIG=.kubeconfig kubectl -n traefik rollout restart deploy/traefik
```

Read the public URLs:

```bash
terraform output url
terraform output grafana
terraform output prometheus
```

The MCP endpoint is the archive URL followed by `/mcp`; found stories are under
`/stories`.

If operations access is needed, retrieve the generated token and append it to
the view URL as `?token=...`:

```bash
terraform output -raw ops_token
```

Follow the coordinator log:

```bash
KUBECONFIG=.kubeconfig kubectl -n archive logs -f deploy/archive
```

### Change the replay or worker count

Terraform does not remember command-line `-var` values. Repeat every custom
option, including `domain` and any registry settings, on each apply and
destroy. The examples below show the custom domain; add your registry options
too if you used them.

Replay all of NewsWire, from 1878 through 1977:

```bash
terraform apply \
  -var domain='archive.example.com' \
  -var from=1878 \
  -var to=1977
```

Add one GPU node:

```bash
terraform apply \
  -var domain='archive.example.com' \
  -var gpus=1
```

To stop judging but keep serving the stories already found:

```bash
terraform apply \
  -var domain='archive.example.com' \
  -var gpus=0 \
  -var workers=0 \
  -var cpu_workers=0
```

### Preserve results and destroy the archive

`terraform destroy` removes the cluster, nodes, load balancer, and volumes.
The finds on the state volume are deleted with it. Copy `found.jsonl` and any
other results you need before destroying the deployment.

From `apps/archive/deploy`, using the same variable values as the apply:

```bash
terraform destroy
```

Stopping the workers does not stop the cluster bill. Only destroying the cloud
resources, or otherwise removing them, stops their ongoing cost.
