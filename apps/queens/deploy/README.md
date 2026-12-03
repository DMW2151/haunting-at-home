# queens on two droplets

`scale.sh` measures how queens scales across machines. It needs no
cluster, registry or image. It creates two droplets in `nyc1`.

| Droplet | Size | Runs |
|---|---|---|
| `queens-space` | `c-2` | the space and the coordinator (`queens -serve`) |
| `queens-workers` | `c-32`, or `SIZE` | the workers (`queens -join`) |

Each worker is its own process in its own systemd scope, which limits it
to one CPU. The workers spread evenly over the CPUs, so on a `c-32`, 16
workers take every second CPU. The workers reach the space over the
droplets' private network. The space has no authentication, so it listens
only on its private address.

## Run it

You need `doctl`, a DigitalOcean API token, and the ssh key named in the
script, both in the account and in `~/.ssh`.

    export DIGITALOCEAN_TOKEN=...
    apps/queens/deploy/scale.sh                # 18-queens with 1, 2, 4, 8 and 16 workers
    apps/queens/deploy/scale.sh -n 17 1 16     # 17-queens with 1 and 16 workers

Each run's output goes to `runs/<time>/`. The `table` there holds the wall
time, the speedup and the efficiency for each worker count. `lscpu.txt`
records the workers' CPUs.

## Cost

Both droplets bill while they exist. The script destroys them when it
exits, even after an error or an interrupt. The default run takes about
25 minutes. Check the
[Droplet pricing](https://www.digitalocean.com/pricing/droplets) before
a run.
