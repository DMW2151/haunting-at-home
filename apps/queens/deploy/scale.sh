#!/usr/bin/env bash
# Measures how queens scales across machines. One droplet
# holds the space and the coordinator. Another runs the workers, each in its
# own cgroup with one CPU, and they join the space over the private network.
# For each worker count, the script counts n-queens and keeps each
# droplet's output in runs/<time>/. Both droplets are destroyed when the
# script exits. Needs doctl, with DIGITALOCEAN_TOKEN or
# DIGITALOCEAN_ACCESS_TOKEN set, and the ssh key $key below, both in the
# account and in ~/.ssh.
#
#   ./scale.sh [-n 18] [workers...]    # default: 1 2 4 8 16; SIZE=c-32
set -euo pipefail
cd "$(dirname "$0")"
export DIGITALOCEAN_ACCESS_TOKEN=${DIGITALOCEAN_ACCESS_TOKEN:-${DIGITALOCEAN_TOKEN:?set DIGITALOCEAN_TOKEN}}

n=18
if [ "${1:-}" = -n ]; then
	n=$2
	shift 2
fi
[ $# -gt 0 ] || set -- 1 2 4 8 16
size=${SIZE:-c-32}
key=lots_of_redis
say() { echo "$(date +%T) $*"; }

bin=$(mktemp -d)/queens
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$bin" ..

key_id=$(doctl compute ssh-key list --format ID,Name --no-header | awk -v k="$key" '$2 == k { print $1 }')
[ -n "$key_id" ] || { echo "scale.sh: the account has no ssh key named $key" >&2; exit 1; }
opts=(-i "$HOME/.ssh/$key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new -o ServerAliveInterval=30)
on() {
	local host=$1
	shift
	ssh "${opts[@]}" "root@$host" "$@"
}

# Set before the create, so that an interrupt during it still destroys the
# droplets.
trap 'say "destroying the droplets"; doctl compute droplet delete -f queens-space queens-workers' EXIT
say "creating queens-space (c-2) and queens-workers ($size); this takes a minute or two"
create() {
	doctl compute droplet create "$1" --region nyc1 --size "$2" \
		--image ubuntu-24-04-x64 --ssh-keys "$key_id" --wait >/dev/null
}
create queens-space c-2 &
space_created=$!
create queens-workers "$size" &
workers_created=$!
wait $space_created
wait $workers_created
get() { doctl compute droplet get "$1" --format "$2" --no-header; }
space=$(get queens-space PublicIPv4)
workers=$(get queens-workers PublicIPv4)
private=$(get queens-space PrivateIPv4)

for host in "$space" "$workers"; do
	say "waiting for ssh to root@$host"
	for try in $(seq 120); do
		if on "$host" true 2>/dev/null; then
			break
		fi
		if [ "$try" = 120 ]; then
			on "$host" true # Shows why ssh fails, and stops the script.
		fi
		sleep 5
	done
	scp -q "${opts[@]}" "$bin" "root@$host:/usr/local/bin/queens"
done

out=runs/$(date +%Y%m%d-%H%M%S)
mkdir -p "$out"
on "$workers" lscpu >"$out/lscpu.txt"
# A droplet's vCPUs are hyperthreads, but lscpu shows no siblings. So the
# workers spread evenly over the CPUs: on c-32, 16 workers take every
# second CPU.
cpus=$(on "$workers" nproc)

for k in "$@"; do
	say "$n-queens with $k workers"
	on "$space" "queens -serve $private:7777 -n $n -workers 0" >"$out/space-$k.log" &
	served=$!
	join=""
	for ((i = 0; i < k; i++)); do
		join+="systemd-run --scope -q -p AllowedCPUs=$((i * cpus / k)) -p CPUQuota=100% "
		join+="queens -join http://$private:7777/mcp -workers 1 & "
	done
	on "$workers" "until (: >/dev/tcp/$private/7777) 2>/dev/null; do sleep 0.1; done; $join wait" \
		>"$out/workers-$k.log" 2>&1
	wait $served
	grep wall "$out/space-$k.log"
done

# The speedup is over the first count's time, scaled to one worker.
for k in "$@"; do
	awk -v k="$k" '/ wall$/ { print k, $(NF - 1) + 0 }' "$out/space-$k.log"
done | awk 'NR == 1 { one = $1 * $2 }
	{ printf "%3d workers %8.1f s %6.2f× %4.0f%%\n", $1, $2, one / $2, 100 * one / $2 / $1 }' |
	tee "$out/table"
