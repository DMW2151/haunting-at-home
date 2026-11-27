output "url" {
  description = "The space's view; its MCP endpoint is /mcp and its metrics /metrics."
  value       = "${local.url}/"
}

output "address" {
  description = "The load balancer's IP, where var.domain's A record must point."
  value       = local.address
}

output "grafana" {
  description = "The archive's dashboard."
  value       = "${local.url}/grafana/"
}

output "prometheus" {
  description = "Prometheus."
  value       = "${local.url}/prometheus/"
}

output "grafana_admin_password" {
  description = "Grafana's admin password; anyone may view without it."
  value       = random_password.grafana.result
  sensitive   = true
}

output "ops_token" {
  description = "The coordinator's token: open the view with ?token=..., or join as ops."
  value       = random_password.ops.result
  sensitive   = true
}


output "kubeconfig" {
  description = "Write the cluster's kubeconfig to .kubeconfig."
  value       = "terraform output -raw kube_config > .kubeconfig"
}

output "kube_config" {
  description = "The cluster's kubeconfig."
  value       = local.kube.raw_config
  sensitive   = true
}

output "logs" {
  description = "Follow the coordinator's log."
  value       = "KUBECONFIG=.kubeconfig kubectl -n archive logs -f deploy/archive"
}
