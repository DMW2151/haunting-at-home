#!/usr/bin/env bash
# Runs GSM8K for each model under the farm, QUORUM(1, 0), and under
# QUORUM(2, 1): one apply per run, all on the same cluster, with the other
# variables at their defaults (200 problems, temperature 0.7, one H100 with
# 32 workers). Each run's score goes to runs/<model>-<n><m>.txt; a run whose
# file exists is skipped, so after a failure the sweep resumes where it
# stopped. Needs what terraform apply needs: DIGITALOCEAN_TOKEN, Docker and
# doctl. Destroy when done: GPU nodes bill by the hour.
#
#   ./sweep.sh [model...]    # default: smollm2:360m qwen2.5:1.5b qwen2.5:3b
set -euo pipefail
cd "$(dirname "$0")"
[ $# -gt 0 ] || set -- smollm2:360m smollm2:1.7b qwen2.5:1.5b qwen2.5:3b qwen2.5:7b
mkdir -p runs
for model in "$@"; do
	for nm in "1 0" "2 1"; do
		read -r n m <<<"$nm"
		out="runs/${model//[:\/]/-}-$n$m.txt"
		if [ -s "$out" ]; then
			echo "have $out"
			continue
		fi
		echo "== $model, QUORUM($n, $m)"
		terraform apply -auto-approve -var model="$model" -var n="$n" -var m="$m"
		terraform output -raw kube_config >.kubeconfig
		KUBECONFIG=.kubeconfig kubectl -n gsm8k logs job/space >"$out.tmp"
		mv "$out.tmp" "$out"
	done
done
echo
grep -H -E "right|wall" runs/*.txt
