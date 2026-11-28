# queens on DigitalOcean Kubernetes. See README.md.
# The provider reads the cluster made here, so to replace it, apply
# -target=digitalocean_kubernetes_cluster.swarm first.

terraform {
  required_version = ">= 1.5"
  required_providers {
    digitalocean = {
      source  = "digitalocean/digitalocean"
      version = "~> 2.0"
    }
    kubernetes = {
      source  = "hashicorp/kubernetes"
      version = "~> 2.0"
    }
  }
}

provider "digitalocean" {} # Reads DIGITALOCEAN_TOKEN.

provider "kubernetes" {
  host                   = digitalocean_kubernetes_cluster.swarm.endpoint
  token                  = digitalocean_kubernetes_cluster.swarm.kube_config[0].token
  cluster_ca_certificate = base64decode(digitalocean_kubernetes_cluster.swarm.kube_config[0].cluster_ca_certificate)
}

variable "name" {
  description = "Name of the cluster and its node pool."
  type        = string
  default     = "swarm-queens"
}

variable "region" {
  description = "DigitalOcean region."
  type        = string
  default     = "nyc1"
}

variable "node_size" {
  description = "Droplet size of every node. c-4 has 4 dedicated vCPUs and 8 GiB, which fits one worker pod of 3 CPUs per node."
  type        = string
  default     = "c-4"
}

variable "workers" {
  description = "Worker pods, one per node. The pool has one more node for the space and the system pods."
  type        = number
  default     = 6
  validation {
    condition     = var.workers >= 1
    error_message = "At least one worker."
  }
}

variable "registry" {
  description = "Container registry name, unique across DigitalOcean. An account has at most one registry."
  type        = string
  default     = "swarm-kiroween"
}

variable "create_registry" {
  description = "Create the registry. Set false to use the account's existing registry, named by var.registry."
  type        = bool
  default     = true
}

data "digitalocean_kubernetes_versions" "current" {
  version_prefix = "1.35."
}

resource "digitalocean_kubernetes_cluster" "swarm" {
  name    = var.name
  region  = var.region
  version = data.digitalocean_kubernetes_versions.current.latest_version

  node_pool {
    name       = "${var.name}-pool"
    size       = var.node_size
    node_count = var.workers + 1
    labels     = { app = "swarm-queens" }
  }

  lifecycle {
    # A newer patch release must not replace a running cluster.
    ignore_changes = [version]
  }
}

resource "digitalocean_container_registry" "swarm" {
  count                  = var.create_registry ? 1 : 0
  name                   = var.registry
  subscription_tier_slug = "starter" # Free: one repository, 500 MB.
}

# The tag is a hash of the build's inputs, so an unchanged checkout builds nothing.

locals {
  root = abspath("${path.module}/../../..")
  build_inputs = sort(concat(
    tolist(fileset(local.root, "**/*.go")),
    ["go.mod", "go.sum", "apps/queens/Dockerfile"],
  ))
  tag   = substr(sha1(join("", [for f in local.build_inputs : filesha1("${local.root}/${f}")])), 0, 12)
  image = "registry.digitalocean.com/${var.registry}/queens:${local.tag}"
}

resource "terraform_data" "image" {
  input            = local.image
  triggers_replace = [local.image]

  provisioner "local-exec" {
    working_dir = local.root
    interpreter = ["/bin/sh", "-ec"]
    command     = <<-EOT
      doctl registry login --access-token "$DIGITALOCEAN_TOKEN" >/dev/null
      docker buildx build --platform linux/amd64 -f apps/queens/Dockerfile -t ${local.image} --push .
    EOT
  }

  depends_on = [digitalocean_container_registry.swarm]
}

variable "worker_cpu" {
  description = "CPUs per worker pod, which is also its number of worker goroutines. 3 fits a c-4 node beside the system pods."
  type        = number
  default     = 3
}

variable "n" {
  description = "Board size. 17 takes about a minute and a half on one core, and 18 about ten minutes."
  type        = number
  default     = 18
}

variable "depth" {
  description = "Rows placed per task. For n=18, depth 3 makes 3420 tasks of about 0.2 s."
  type        = number
  default     = 3
}

variable "run" {
  description = "Change it to run the same job again."
  type        = number
  default     = 1
}

# The jobs are replaced, and the job runs again, whenever this changes.
resource "terraform_data" "run" {
  input = {
    image   = terraform_data.image.output
    n       = var.n
    depth   = var.depth
    workers = var.workers
    run     = var.run
  }
}

resource "kubernetes_namespace_v1" "swarm" {
  metadata {
    name = "swarm"
  }
}

resource "digitalocean_container_registry_docker_credentials" "swarm" {
  registry_name = var.registry
  depends_on    = [digitalocean_container_registry.swarm]
}

resource "kubernetes_secret_v1" "registry" {
  metadata {
    name      = "registry"
    namespace = kubernetes_namespace_v1.swarm.metadata[0].name
  }
  type = "kubernetes.io/dockerconfigjson"
  data = {
    ".dockerconfigjson" = digitalocean_container_registry_docker_credentials.swarm.docker_credentials
  }
}

# MCP here has no authentication, so the space is only inside the cluster.
resource "kubernetes_service_v1" "space" {
  metadata {
    name      = "space"
    namespace = kubernetes_namespace_v1.swarm.metadata[0].name
  }
  spec {
    selector = { app = "space" }
    port {
      port        = 7777
      target_port = 7777
    }
  }
}

resource "kubernetes_job_v1" "space" {
  metadata {
    name      = "space"
    namespace = kubernetes_namespace_v1.swarm.metadata[0].name
  }
  # A wrong count fails the pod, and so the apply.
  wait_for_completion = true
  timeouts {
    create = "60m"
  }
  spec {
    backoff_limit = 0 # Rerun by applying with another var.run.
    template {
      metadata {
        labels = { app = "space" }
      }
      spec {
        restart_policy = "Never"
        image_pull_secrets {
          name = kubernetes_secret_v1.registry.metadata[0].name
        }
        container {
          name  = "space"
          image = terraform_data.image.output
          args = [
            "-serve", ":7777", "-workers", "0",
            "-n", tostring(var.n), "-depth", tostring(var.depth),
          ]
          port {
            container_port = 7777
          }
          resources {
            requests = { cpu = "1", memory = "512Mi" }
            limits   = { cpu = "1", memory = "1Gi" }
          }
        }
      }
    }
  }
  lifecycle {
    replace_triggered_by = [terraform_data.run]
  }
}

resource "kubernetes_job_v1" "workers" {
  metadata {
    name      = "workers"
    namespace = kubernetes_namespace_v1.swarm.metadata[0].name
  }
  wait_for_completion = false
  spec {
    parallelism   = var.workers
    completions   = var.workers # Each worker pod exits 0 when it takes the pill.
    backoff_limit = 6           # A deleted or crashed worker pod is replaced.
    template {
      metadata {
        labels = { app = "worker" }
      }
      spec {
        restart_policy = "OnFailure"
        image_pull_secrets {
          name = kubernetes_secret_v1.registry.metadata[0].name
        }
        # One worker to a node, apart from the space. Pods that share a
        # node can share its physical cores and run slower.
        affinity {
          pod_anti_affinity {
            required_during_scheduling_ignored_during_execution {
              topology_key = "kubernetes.io/hostname"
              label_selector {
                match_expressions {
                  key      = "app"
                  operator = "In"
                  values   = ["worker", "space"]
                }
              }
            }
          }
        }
        container {
          name  = "worker"
          image = terraform_data.image.output
          args = [
            "-join", "http://space.swarm.svc.cluster.local:7777/mcp",
            "-workers", tostring(var.worker_cpu),
          ]
          resources {
            # Go sets GOMAXPROCS from the CPU limit.
            requests = { cpu = tostring(var.worker_cpu), memory = "256Mi" }
            limits   = { cpu = tostring(var.worker_cpu), memory = "512Mi" }
          }
        }
      }
    }
  }
  lifecycle {
    replace_triggered_by = [terraform_data.run]
  }
}

output "image" {
  value = terraform_data.image.output
}

output "kube_config" {
  description = "A kubeconfig for the cluster, with a token that expires."
  value       = digitalocean_kubernetes_cluster.swarm.kube_config[0].raw_config
  sensitive   = true
}

output "logs" {
  description = "The count and wall time from the space pod."
  value = join(" && ", [
    "terraform output -raw kube_config > .kubeconfig",
    "KUBECONFIG=.kubeconfig kubectl -n swarm logs job/space",
  ])
}
