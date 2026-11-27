# GSM8K on DigitalOcean Kubernetes. See README.md and .kiro/specs/gsm8k.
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
  description = "Name of the cluster and its node pools."
  type        = string
  default     = "swarm-gsm8k"
}

variable "region" {
  description = "DigitalOcean region. It must offer GPU droplets of gpu_size."
  type        = string
  default     = "nyc2"
}

variable "cpu_size" {
  description = "Droplet size of the CPU node, which runs the space, the coordinator and the system pods."
  type        = string
  default     = "s-2vcpu-4gb"
}

variable "gpu_size" {
  description = "Droplet size of the GPU nodes. The default is one H100 with 80 GB."
  type        = string
  default     = "gpu-h100x1-80gb"
}

variable "gpus" {
  description = "GPU nodes, one worker pod each."
  type        = number
  default     = 1
  validation {
    condition     = var.gpus >= 1
    error_message = "At least one GPU node."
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
  # Before 1.37, DOKS runs the NVIDIA device plugin by default.
  version_prefix = "1.35."
}

resource "digitalocean_kubernetes_cluster" "swarm" {
  name    = var.name
  region  = var.region
  version = data.digitalocean_kubernetes_versions.current.latest_version

  node_pool {
    name       = "${var.name}-cpu"
    size       = var.cpu_size
    node_count = 1
  }

  lifecycle {
    ignore_changes = [version] # A newer patch must not replace the cluster.
  }
}

resource "digitalocean_kubernetes_node_pool" "gpu" {
  cluster_id = digitalocean_kubernetes_cluster.swarm.id
  name       = "${var.name}-gpu"
  size       = var.gpu_size
  node_count = var.gpus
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
    ["go.mod", "go.sum", "apps/gsm8k/Dockerfile", "apps/gsm8k/data/test.jsonl"],
  ))
  tag   = substr(sha1(join("", [for f in local.build_inputs : filesha1("${local.root}/${f}")])), 0, 12)
  image = "registry.digitalocean.com/${var.registry}/gsm8k:${local.tag}"
}

resource "terraform_data" "image" {
  input            = local.image
  triggers_replace = [local.image]

  provisioner "local-exec" {
    working_dir = local.root
    interpreter = ["/bin/sh", "-ec"]
    command     = <<-EOT
      doctl registry login --access-token "$DIGITALOCEAN_TOKEN" >/dev/null
      docker buildx build --platform linux/amd64 -f apps/gsm8k/Dockerfile -t ${local.image} --push .
    EOT
  }

  depends_on = [digitalocean_container_registry.swarm]
}


variable "model" {
  description = "Ollama model every worker uses."
  type        = string
  default     = "smollm2:1.7b"
}

variable "workers_per_gpu" {
  description = "Workers per GPU node, which is also the number of Ollama's parallel requests there. QUORUM(n, m) needs n + m workers in all."
  type        = number
  default     = 32
}

variable "problems" {
  description = "Problems to run, from the start of the test set. The test set has 1319."
  type        = number
  default     = 200
}

variable "n" {
  description = "The n of QUORUM(n, m), which is the number of answers asked for first. n = 1 and m = 0 is the farm."
  type        = number
  default     = 2
}

variable "m" {
  description = "The m of QUORUM(n, m), which is the number of tiebreak answers asked for when the first n have no majority."
  type        = number
  default     = 1
}

variable "run" {
  description = "Change it to run the same eval again."
  type        = number
  default     = 1
}

locals {
  ollama        = "ollama/ollama:0.40.16"
  ollama_script = <<-EOT
    ollama serve & server=$!
    until ollama list >/dev/null 2>&1; do sleep 1; done
    ollama pull "$MODEL" && touch /shared/ready
    until [ -f /shared/done ]; do sleep 2; done
    kill $server; wait $server; exit 0
  EOT
  worker_script = <<-EOT
    i=0
    until [ -f /shared/ready ]; do i=$((i+1)); [ $i -gt 900 ] && { touch /shared/done; exit 1; }; sleep 1; done
    /gsm8k -join http://space.gsm8k.svc.cluster.local:7777/mcp -workers ${var.workers_per_gpu} \
      -model "$MODEL" -ollama http://127.0.0.1:11434
    s=$?
    touch /shared/done
    exit $s
  EOT
}

# The jobs are replaced, and the eval runs again, whenever this changes.
resource "terraform_data" "run" {
  input = {
    image           = terraform_data.image.output
    gpus            = var.gpus
    model           = var.model
    workers_per_gpu = var.workers_per_gpu
    problems        = var.problems
    n               = var.n
    m               = var.m
    run             = var.run
  }
}

resource "kubernetes_namespace_v1" "gsm8k" {
  metadata {
    name = "gsm8k"
  }
  depends_on = [digitalocean_kubernetes_node_pool.gpu]
}

resource "digitalocean_container_registry_docker_credentials" "swarm" {
  registry_name = var.registry
  depends_on    = [digitalocean_container_registry.swarm]
}

resource "kubernetes_secret_v1" "registry" {
  metadata {
    name      = "registry"
    namespace = kubernetes_namespace_v1.gsm8k.metadata[0].name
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
    namespace = kubernetes_namespace_v1.gsm8k.metadata[0].name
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
    namespace = kubernetes_namespace_v1.gsm8k.metadata[0].name
  }
  # The apply returns when the coordinator has graded the eval.
  wait_for_completion = true
  timeouts {
    create = "90m"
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
            "-serve", ":7777", "-workers", "0", "-problems", tostring(var.problems),
            "-n", tostring(var.n), "-m", tostring(var.m), "-model", var.model,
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
    namespace = kubernetes_namespace_v1.gsm8k.metadata[0].name
  }
  wait_for_completion = false
  spec {
    parallelism   = var.gpus
    completions   = var.gpus # One pod per GPU node: each asks for the node's one GPU.
    backoff_limit = 4
    template {
      metadata {
        labels = { app = "worker" }
      }
      spec {
        restart_policy = "Never" # A failed pod is replaced whole, with a fresh model server.
        image_pull_secrets {
          name = kubernetes_secret_v1.registry.metadata[0].name
        }
        toleration {
          key      = "nvidia.com/gpu"
          operator = "Exists"
          effect   = "NoSchedule"
        }
        volume {
          name = "shared"
          empty_dir {}
        }
        container {
          name    = "ollama"
          image   = local.ollama
          command = ["/bin/sh", "-c", local.ollama_script]
          env {
            name  = "MODEL"
            value = var.model
          }
          env {
            name  = "OLLAMA_NUM_PARALLEL"
            value = tostring(var.workers_per_gpu)
          }
          env {
            name  = "OLLAMA_KEEP_ALIVE"
            value = "-1" # Keep the model in GPU memory for the whole eval.
          }
          volume_mount {
            name       = "shared"
            mount_path = "/shared"
          }
          resources {
            # About 70 MB of finished prompts a slot.
            requests = { cpu = "2", memory = "16Gi" }
            limits   = { "nvidia.com/gpu" = "1", memory = "96Gi" }
          }
        }
        container {
          name    = "worker"
          image   = terraform_data.image.output
          command = ["/busybox/sh", "-c", local.worker_script]
          env {
            name  = "MODEL"
            value = var.model
          }
          volume_mount {
            name       = "shared"
            mount_path = "/shared"
          }
          resources {
            requests = { cpu = "500m", memory = "256Mi" }
            limits   = { memory = "512Mi" }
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
  description = "The score and wall time from the space pod, and each worker pod's answers."
  value = join(" && ", [
    "terraform output -raw kube_config > .kubeconfig",
    "KUBECONFIG=.kubeconfig kubectl -n gsm8k logs job/space",
    "KUBECONFIG=.kubeconfig kubectl -n gsm8k logs -l app=worker -c worker",
  ])
}
