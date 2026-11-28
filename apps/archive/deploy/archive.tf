locals {
  ns    = kubernetes_namespace_v1.archive.metadata[0].name
  model = "h2o-lightning-4b" # Workers are h2o-lightning-4b-<uuid>.
  # A slot on its GPU's llama-server for each worker.
  slots = var.gpus > 0 ? ceil(var.workers / var.gpus) : 1
  workers = [for i in range(var.workers) : {
    name  = "${local.model}-${random_uuid.worker[i].result}"
    token = random_password.worker[i].result
  }]
  cpu_workers = [for i in range(var.cpu_workers) : {
    name  = "${local.model}-${random_uuid.cpu_worker[i].result}"
    token = random_password.cpu_worker[i].result
  }]
  # Each set of workers is a StatefulSet that asks its own llama-server. A
  # CPU node judges a story in minutes, not seconds.
  fleets = {
    worker       = { replicas = var.workers, llama = "llama", timeout = "90s" }
    "worker-cpu" = { replicas = var.cpu_workers, llama = "llama-cpu", timeout = "10m" }
  }
  tokens = join("\n", concat(
    [for w in concat(local.workers, local.cpu_workers) : "${sha256(w.token)} ${w.name} guest"],
    ["${sha256(random_password.ops.result)} ops coordinator"],
  ))
  nonroot = 65532 # The distroless image's user, which must own its volumes.
}

resource "random_uuid" "worker" {
  count = var.workers
}

resource "random_password" "worker" {
  count   = var.workers
  length  = 40
  special = false
}

resource "random_uuid" "cpu_worker" {
  count = var.cpu_workers
}

resource "random_password" "cpu_worker" {
  count   = var.cpu_workers
  length  = 40
  special = false
}

resource "random_password" "ops" {
  length  = 40
  special = false
}

resource "kubernetes_secret_v1" "tokens" {
  metadata {
    name      = "tokens"
    namespace = local.ns
  }
  data = { tokens = local.tokens }
}

resource "kubernetes_persistent_volume_claim_v1" "store" {
  metadata {
    name      = "store"
    namespace = local.ns
  }
  spec {
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = "do-block-storage"
    resources {
      requests = { storage = "${var.store_gb}Gi" }
    }
  }
  wait_until_bound = false # DigitalOcean binds on first use.
}

resource "kubernetes_deployment_v1" "store" {
  wait_for_rollout = false # Apply returns; the pods come up on their own.
  metadata {
    name      = "store"
    namespace = local.ns
  }
  spec {
    replicas = 1
    strategy {
      type = "Recreate" # Its volume attaches to one node at a time.
    }
    selector {
      match_labels = { app = "store" }
    }
    template {
      metadata {
        labels = { app = "store" }
      }
      spec {
        security_context {
          fs_group = local.nonroot
        }
        container {
          name  = "store"
          image = terraform_data.image.output
          args  = ["-store", ":8080", "-data", "/data"]
          port {
            container_port = 8080
          }
          volume_mount {
            name       = "data"
            mount_path = "/data"
          }
          resources {
            requests = { cpu = "50m", memory = "64Mi" }
          }
        }
        volume {
          name = "data"
          persistent_volume_claim {
            claim_name = kubernetes_persistent_volume_claim_v1.store.metadata[0].name
          }
        }
      }
    }
  }
}

resource "kubernetes_service_v1" "store" {
  metadata {
    name      = "store"
    namespace = local.ns
  }
  spec {
    selector = { app = "store" }
    port {
      port = 8080
    }
  }
}

resource "kubernetes_persistent_volume_claim_v1" "state" {
  metadata {
    name      = "state"
    namespace = local.ns
  }
  spec {
    access_modes       = ["ReadWriteOnce"]
    storage_class_name = "do-block-storage"
    resources {
      requests = { storage = "1Gi" }
    }
  }
  wait_until_bound = false
}

resource "kubernetes_deployment_v1" "archive" {
  wait_for_rollout = false # Apply returns; the pods come up on their own.
  metadata {
    name      = "archive"
    namespace = local.ns
  }
  spec {
    replicas = 1
    strategy {
      type = "Recreate" # One coordinator, and its volume attaches to one node at a time.
    }
    selector {
      match_labels = { app = "archive" }
    }
    template {
      metadata {
        labels = { app = "archive" }
        annotations = {
          "tokens-sha1" = sha1(local.tokens) # New tokens restart the space.
        }
      }
      spec {
        security_context {
          fs_group = local.nonroot
        }
        container {
          name  = "archive"
          image = terraform_data.image.output
          args = [
            "-serve", ":7777", "-data", "/state", "-tokens", "/tokens/tokens",
            "-source", "http://store.${local.ns}.svc.cluster.local:8080/",
            "-n", tostring(var.n), "-m", tostring(var.m),
            "-from", tostring(var.from), "-to", tostring(var.to),
          ]
          port {
            container_port = 7777
          }
          readiness_probe {
            http_get {
              path = "/metrics"
              port = 7777
            }
          }
          volume_mount {
            name       = "state"
            mount_path = "/state"
          }
          volume_mount {
            name       = "tokens"
            mount_path = "/tokens"
          }
          resources {
            requests = { cpu = "200m", memory = "512Mi" }
          }
        }
        volume {
          name = "state"
          persistent_volume_claim {
            claim_name = kubernetes_persistent_volume_claim_v1.state.metadata[0].name
          }
        }
        volume {
          name = "tokens"
          secret {
            secret_name = kubernetes_secret_v1.tokens.metadata[0].name
          }
        }
      }
    }
  }
}

resource "kubernetes_service_v1" "archive" {
  metadata {
    name      = "archive"
    namespace = local.ns
  }
  spec {
    selector = { app = "archive" }
    port {
      port = 7777
    }
  }
}

resource "kubernetes_deployment_v1" "llama" {
  wait_for_rollout = false # Apply returns; the pods come up on their own.
  metadata {
    name      = "llama"
    namespace = local.ns
  }
  spec {
    replicas = var.gpus
    selector {
      match_labels = { app = "llama" }
    }
    # Each pod holds its node's only GPU.
    strategy {
      type = "Recreate"
    }
    template {
      metadata {
        labels = { app = "llama" }
      }
      spec {
        toleration { # DOKS taints its GPU nodes.
          key      = "nvidia.com/gpu"
          operator = "Exists"
          effect   = "NoSchedule"
        }
        container {
          name = "llama"
          # Build 11773 or later answers decisions at /v1/systemone.
          image = "ghcr.io/ggml-org/llama.cpp:server-cuda-b12375"
          args = [
            "-hf", var.model, "--no-mmproj", "--alias", local.model, "-ngl", "999",
            "-np", tostring(local.slots), "--no-kv-unified", "-c", tostring(local.slots * 8192),
            "-b", "8192", "-ub", "4096",
            "--host", "0.0.0.0", "--port", "8080",
          ]
          env { # Where -hf downloads the model, once a pod.
            name  = "LLAMA_CACHE"
            value = "/cache"
          }
          port {
            container_port = 8080
          }
          readiness_probe { # Ready once the model is loaded.
            http_get {
              path = "/health"
              port = 8080
            }
            period_seconds = 10
          }
          volume_mount {
            name       = "cache"
            mount_path = "/cache"
          }
          resources {
            requests = { cpu = "1", memory = "8Gi" }
            limits   = { "nvidia.com/gpu" = "1" }
          }
        }
        volume {
          name = "cache"
          empty_dir {}
        }
      }
    }
  }
}

resource "kubernetes_service_v1" "llama" {
  metadata {
    name      = "llama"
    namespace = local.ns
  }
  spec {
    selector = { app = "llama" }
    port {
      port = 8080
    }
  }
}

# llama-server on the CPU node, with a slot for each CPU worker.
resource "kubernetes_deployment_v1" "llama_cpu" {
  wait_for_rollout = false # Apply returns; the pods come up on their own.
  metadata {
    name      = "llama-cpu"
    namespace = local.ns
  }
  spec {
    replicas = var.cpu_workers > 0 ? 1 : 0
    selector {
      match_labels = { app = "llama-cpu" }
    }
    strategy {
      type = "Recreate" # One pod fits the node.
    }
    template {
      metadata {
        labels = { app = "llama-cpu" }
      }
      spec {
        node_selector = { "doks.digitalocean.com/node-pool" = "${var.name}-llm" }
        toleration {
          key      = "llm"
          operator = "Exists"
          effect   = "NoSchedule"
        }
        container {
          name  = "llama"
          image = "ghcr.io/ggml-org/llama.cpp:server-b12375"
          args = [
            "-hf", var.cpu_model, "--no-mmproj", "--alias", local.model, "-t", "4",
            "-np", tostring(var.cpu_workers), "--no-kv-unified", "-c", tostring(var.cpu_workers * 8192),
            "--host", "0.0.0.0", "--port", "8080",
          ]
          env { # Where -hf downloads the model, once a pod.
            name  = "LLAMA_CACHE"
            value = "/cache"
          }
          port {
            container_port = 8080
          }
          readiness_probe { # Ready once the model is loaded.
            http_get {
              path = "/health"
              port = 8080
            }
            period_seconds = 10
          }
          volume_mount {
            name       = "cache"
            mount_path = "/cache"
          }
          # The node's 4 vCPUs. The model and its slots take about 4 GB.
          resources {
            requests = { cpu = "3", memory = "5Gi" }
          }
        }
        volume {
          name = "cache"
          empty_dir {}
        }
      }
    }
  }
}

resource "kubernetes_service_v1" "llama_cpu" {
  metadata {
    name      = "llama-cpu"
    namespace = local.ns
  }
  spec {
    selector = { app = "llama-cpu" }
    port {
      port = 8080
    }
  }
}

resource "kubernetes_secret_v1" "worker_tokens" {
  metadata {
    name      = "worker-tokens"
    namespace = local.ns
  }
  data = merge(
    { for i, w in local.workers : "worker-${i}" => w.token },
    { for i, w in local.cpu_workers : "worker-cpu-${i}" => w.token },
  )
}

resource "kubernetes_service_v1" "worker" {
  metadata {
    name      = "worker"
    namespace = local.ns
  }
  spec {
    cluster_ip = "None" # The StatefulSet's headless service.
    selector   = { app = "worker" }
  }
}

# A StatefulSet, so that each pod finds its token by its name.
resource "kubernetes_stateful_set_v1" "worker" {
  for_each         = local.fleets
  wait_for_rollout = false # Apply returns; the pods come up on their own.
  metadata {
    name      = each.key
    namespace = local.ns
  }
  spec {
    replicas     = each.value.replicas
    service_name = kubernetes_service_v1.worker.metadata[0].name
    selector {
      match_labels = { app = each.key }
    }
    template {
      metadata {
        labels = { app = each.key }
      }
      spec {
        container {
          name  = "worker"
          image = terraform_data.image.output
          args = [
            "-join", "http://archive.${local.ns}.svc.cluster.local:7777/mcp",
            "-token-file", "/tokens/$(POD_NAME)",
            "-llama", "http://${each.value.llama}.${local.ns}.svc.cluster.local:8080",
            "-timeout", each.value.timeout,
          ]
          env {
            name = "POD_NAME"
            value_from {
              field_ref {
                field_path = "metadata.name"
              }
            }
          }
          volume_mount {
            name       = "tokens"
            mount_path = "/tokens"
            read_only  = true
          }
          # A worker mostly waits on the model, so it needs little CPU.
          resources {
            requests = { cpu = "25m", memory = "32Mi" }
          }
        }
        volume {
          name = "tokens"
          secret {
            secret_name = kubernetes_secret_v1.worker_tokens.metadata[0].name
          }
        }
      }
    }
  }

  lifecycle {
    precondition {
      condition     = each.value.replicas == 0 || each.value.replicas >= var.n + var.m
      error_message = "QUORUM(n, m) needs no workers or at least n + m in each StatefulSet."
    }
  }
}

moved {
  from = kubernetes_stateful_set_v1.worker
  to   = kubernetes_stateful_set_v1.worker["worker"]
}
