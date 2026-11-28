# The archive on DigitalOcean Kubernetes. See .kiro/specs/archive/design.md.
# The providers read the cluster made here, so replacing it needs a destroy.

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
    helm = {
      source  = "hashicorp/helm"
      version = "~> 2.17"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.0"
    }
  }
}

provider "digitalocean" {} # Reads DIGITALOCEAN_TOKEN.

locals {
  kube = digitalocean_kubernetes_cluster.archive.kube_config[0]
}

provider "kubernetes" {
  host                   = digitalocean_kubernetes_cluster.archive.endpoint
  token                  = local.kube.token
  cluster_ca_certificate = base64decode(local.kube.cluster_ca_certificate)
}

provider "helm" {
  kubernetes {
    host                   = digitalocean_kubernetes_cluster.archive.endpoint
    token                  = local.kube.token
    cluster_ca_certificate = base64decode(local.kube.cluster_ca_certificate)
  }
}

data "digitalocean_kubernetes_versions" "current" {
  # Before 1.37, DOKS runs the NVIDIA device plugin by default.
  version_prefix = "1.35."
}

resource "digitalocean_kubernetes_cluster" "archive" {
  name                 = var.name
  region               = var.region
  version              = data.digitalocean_kubernetes_versions.current.latest_version
  registry_integration = true # Its nodes pull from the registry.
  ha                   = var.ha
  auto_upgrade         = true # Patch releases, in the maintenance window.
  surge_upgrade        = true # New nodes come up before old ones drain.

  maintenance_policy {
    day        = "sunday"
    start_time = "04:00"
  }

  node_pool {
    name       = "${var.name}-cpu"
    size       = var.node_size
    node_count = var.nodes
  }

  lifecycle {
    ignore_changes = [version] # A newer patch must not replace the cluster.
  }

  depends_on = [digitalocean_container_registry.swarm]
}

resource "digitalocean_kubernetes_node_pool" "gpu" {
  count      = var.gpus > 0 ? 1 : 0
  cluster_id = digitalocean_kubernetes_cluster.archive.id
  name       = "${var.name}-gpu"
  size       = var.gpu_size
  node_count = var.gpus
}

# A node for the CPU llama-server alone. Its taint keeps other pods off.
resource "digitalocean_kubernetes_node_pool" "llm" {
  count      = var.cpu_workers > 0 ? 1 : 0
  cluster_id = digitalocean_kubernetes_cluster.archive.id
  name       = "${var.name}-llm"
  size       = var.node_size
  node_count = 1
  taint {
    key    = "llm"
    value  = "cpu"
    effect = "NoSchedule"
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
    tolist(fileset(local.root, "srv/*.html")),
    tolist(fileset(local.root, "apps/archive/*.html")),
    ["apps/archive/protocol.md"],
    ["go.mod", "go.sum", "apps/archive/Dockerfile"],
  ))
  tag   = substr(sha1(join("", [for f in local.build_inputs : filesha1("${local.root}/${f}")])), 0, 12)
  image = "registry.digitalocean.com/${var.registry}/archive:${local.tag}"
}

resource "terraform_data" "image" {
  input            = local.image
  triggers_replace = [local.image]

  provisioner "local-exec" {
    working_dir = local.root
    interpreter = ["/bin/sh", "-ec"]
    command     = <<-EOT
      doctl registry login --access-token "$DIGITALOCEAN_TOKEN" >/dev/null
      docker buildx build --platform linux/amd64 -f apps/archive/Dockerfile -t ${local.image} --push .
    EOT
  }

  depends_on = [digitalocean_container_registry.swarm]
}

resource "kubernetes_namespace_v1" "archive" {
  metadata {
    name = "archive"
  }
}
