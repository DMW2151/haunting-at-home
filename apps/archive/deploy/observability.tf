# No metrics-server, because its chart makes RBAC objects that DOKS forbids deleting.

# kube-state-metrics turns on DigitalOcean's advanced metrics.
resource "helm_release" "kube_state_metrics" {
  name       = "kube-state-metrics"
  repository = "https://prometheus-community.github.io/helm-charts"
  chart      = "kube-state-metrics"
  version    = "9.1.0"
  namespace  = "kube-system"
  wait       = false
}

resource "helm_release" "prometheus" {
  name       = "prometheus"
  wait       = false # Apply returns; the pods come up on their own.
  repository = "https://prometheus-community.github.io/helm-charts"
  chart      = "prometheus"
  version    = "30.0.0"
  namespace  = local.ns
  values = [yamlencode({
    alertmanager             = { enabled = false }
    kube-state-metrics       = { enabled = false } # Its own release, in kube-system.
    prometheus-node-exporter = { enabled = true }
    prometheus-pushgateway   = { enabled = false }
    server = {
      prefixURL        = "/prometheus"
      baseURL          = "${local.url}/prometheus"
      retention        = "30d"
      persistentVolume = { size = "8Gi", storageClass = "do-block-storage" }
    }
    extraScrapeConfigs = yamlencode([{
      job_name        = "archive"
      scrape_interval = "15s"
      static_configs  = [{ targets = ["archive.${local.ns}.svc.cluster.local:7777"] }]
    }])
  })]
}

resource "random_password" "grafana" {
  length  = 24
  special = false
}

resource "helm_release" "grafana" {
  name       = "grafana"
  wait       = false # Apply returns; the pods come up on their own.
  repository = "https://grafana-community.github.io/helm-charts"
  chart      = "grafana"
  version    = "14.5.0"
  namespace  = local.ns
  values = [yamlencode({
    adminPassword = random_password.grafana.result
    resources     = { requests = { cpu = "250m", memory = "256Mi" } }
    livenessProbe = {
      httpGet             = { path = "/api/health", port = "grafana" }
      initialDelaySeconds = 300
      timeoutSeconds      = 30
      failureThreshold    = 10
    }
    "grafana.ini" = {
      server           = { root_url = "${local.url}/grafana/", serve_from_sub_path = true }
      "auth.anonymous" = { enabled = true, org_role = "Viewer" }
      dashboards       = { default_home_dashboard_path = "/var/lib/grafana/dashboards/default/archive.json" }
    }
    datasources = {
      "datasources.yaml" = {
        apiVersion = 1
        datasources = [{
          name      = "Prometheus"
          uid       = "prometheus"
          type      = "prometheus"
          access    = "proxy"
          isDefault = true
          url       = "http://prometheus-server.${local.ns}.svc.cluster.local/prometheus"
        }]
      }
    }
    dashboardProviders = {
      "dashboardproviders.yaml" = {
        apiVersion = 1
        providers = [{
          name    = "default"
          orgId   = 1
          type    = "file"
          options = { path = "/var/lib/grafana/dashboards/default" }
        }]
      }
    }
    dashboards = {
      default = {
        archive = { json = local.dashboard }
        # The cluster's dashboards come from grafana.com, pinned.
        nodes      = { gnetId = 1860, revision = 46, datasource = "Prometheus" }  # Node Exporter Full
        kubernetes = { gnetId = 15757, revision = 43, datasource = "Prometheus" } # Kubernetes / Views / Global
        k8s-nodes  = { gnetId = 15759, revision = 40, datasource = "Prometheus" } # Kubernetes / Views / Nodes
      }
    }
  })]
}


locals {
  stats = {
    "Year being read"           = "swarm_archive_year"
    "Stories decided"           = "swarm_archive_stories_total"
    "Found"                     = "swarm_archive_found_total"
    "Active clients"            = "sum(swarm_clients_active)"
    "Open sessions"             = "swarm_sessions"
    "Sent to tiebreak, last 1h" = "increase(swarm_quorum_escalated_total[1h])"
    "Left in this job"          = "sum(swarm_quorum_tasks_total) - (sum(swarm_quorum_decisions_total) or vector(0))"
    # A take or rd that finds nothing is not a failure.
    "Failed calls, %, last 1h" = "100 * (sum(increase(swarm_calls_total{outcome=~\"error|forbidden|rate_limited\"}[1h])) or vector(0)) / sum(increase(swarm_calls_total[1h]))"
  }
  charts = [
    ["Found, per hour", "rate(swarm_archive_found_total[1h]) * 3600", "found"],
    ["Decided per minute, by how", "sum by (how) (rate(swarm_quorum_decisions_total[5m])) * 60", "{{how}}"],
    ["Votes per second", "rate(swarm_quorum_votes_total[1m])", "votes"],
    ["Active clients, by role", "sum by (role) (swarm_clients_active)", "{{role}}"],
    ["Calls per second, by outcome", "sum by (outcome) (rate(swarm_calls_total[1m]))", "{{outcome}}"],
    ["Failed calls, % of all, by outcome",
      "100 * sum by (outcome) (rate(swarm_calls_total{outcome=~\"error|forbidden|rate_limited\"}[5m])) / scalar(sum(rate(swarm_calls_total[5m])))",
    "{{outcome}}"],
    # An agent that misreads the protocol shows up here first.
    ["Refused calls per minute, by tool", "sum by (tool) (rate(swarm_calls_total{outcome=\"forbidden\"}[5m])) * 60", "{{tool}}"],
    ["Call latency, ms, by tool",
      "1000 * sum by (tool) (rate(swarm_call_seconds_sum[5m])) / sum by (tool) (rate(swarm_call_seconds_count[5m]))",
    "{{tool}}"],
    ["Withdrawn from quiet workers, per hour", "rate(swarm_quorum_withdrawn_total[1h]) * 3600", "withdrawn"],
    ["Leases lapsed, per hour", "sum(rate(swarm_changes_total{op=\"expire\"}[1h])) * 3600", "lapsed"],
    ["Answers ignored (unasked, second or late), per hour", "rate(swarm_quorum_ignored_total[1h]) * 3600", "ignored"],
    ["Tuples stored, by tag", "sum by (tag) (swarm_tuples{state=\"stored\"})", "{{tag}}"],
    ["Tuples leased, by tag", "sum by (tag) (swarm_tuples{state=\"leased\"})", "{{tag}}"],
  ]
  source = { type = "prometheus", uid = "prometheus" }
  dashboard = jsonencode({
    uid           = "archive"
    title         = "The archive"
    refresh       = "10s"
    schemaVersion = 39
    time          = { from = "now-6h", to = "now" }
    panels = concat(
      [for i, title in keys(local.stats) : {
        id         = i + 1
        title      = title
        type       = "stat"
        datasource = local.source
        gridPos    = { x = 3 * i, y = 0, w = 3, h = 4 } # Eight to a row.
        targets    = [{ refId = "A", expr = local.stats[title], datasource = local.source }]
      }],
      [{
        id      = 50
        title   = "Stories found"
        type    = "text"
        gridPos = { x = 0, y = 4, w = 24, h = 3 }
        options = {
          mode = "markdown"
          # Absolute, because Grafana puts a link that starts with / under /grafana.
          content = "Every story the vote judged supernatural, newest first, with its votes: **[read the stories found](${local.url}/stories)** ([json](${local.url}/stories.json)). The space itself, live: [the view](${local.url}/)."
        }
      }],
      [for i, c in local.charts : {
        id         = 100 + i
        title      = c[0]
        type       = "timeseries"
        datasource = local.source
        gridPos    = { x = 12 * (i % 2), y = 7 + 8 * floor(i / 2), w = 12, h = 8 }
        targets    = [{ refId = "A", expr = c[1], legendFormat = c[2], datasource = local.source }]
      }],
    )
  })
}
