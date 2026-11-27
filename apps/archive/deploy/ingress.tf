# The domain's A record must point at the load balancer before Let's
# Encrypt checks it.

resource "helm_release" "traefik" {
  name             = "traefik"
  repository       = "https://traefik.github.io/charts"
  chart            = "traefik"
  version          = "42.4.2"
  namespace        = "traefik"
  create_namespace = true
  wait             = true # Until the load balancer has its address.
  values = [yamlencode({
    service = {
      annotations = { "service.beta.kubernetes.io/do-loadbalancer-name" = var.name }
    }
    ports = {
      web = {
        http = {
          redirections = {
            entryPoint = { to = "websecure", scheme = "https", permanent = true }
          }
        }
      }
    }
    certificatesResolvers = {
      letsencrypt = {
        acme = {
          storage = "/data/acme.json"
          # Until the new pod takes traffic.
          httpChallenge = { entryPoint = "web", delay = "30s" }
        }
      }
    }
    persistence    = { enabled = true, size = "1Gi" } # DigitalOcean's smallest volume.
    updateStrategy = { type = "Recreate" }            # Only one pod can mount the volume.
    # Traefik refuses a certificate store that its group may write.
    podSecurityContext = { fsGroup = 65532, fsGroupChangePolicy = "OnRootMismatch" }
    deployment = {
      initContainers = [{
        name         = "acme-permissions"
        image        = "busybox:1.37"
        command      = ["sh", "-c", "touch /data/acme.json && chmod 600 /data/acme.json"]
        volumeMounts = [{ name = "data", mountPath = "/data" }]
      }]
    }
  })]
}

data "kubernetes_service_v1" "traefik" {
  metadata {
    name      = "traefik"
    namespace = helm_release.traefik.namespace
  }
}

locals {
  address = data.kubernetes_service_v1.traefik.status[0].load_balancer[0].ingress[0].ip
  url     = "https://${var.domain}"
}

resource "kubernetes_ingress_v1" "archive" {
  metadata {
    name      = "archive"
    namespace = local.ns
    annotations = {
      "traefik.ingress.kubernetes.io/router.entrypoints"      = "websecure"
      "traefik.ingress.kubernetes.io/router.tls"              = "true"
      "traefik.ingress.kubernetes.io/router.tls.certresolver" = "letsencrypt"
    }
  }
  spec {
    ingress_class_name = "traefik"
    rule {
      host = var.domain
      http {
        dynamic "path" {
          for_each = {
            "/"           = { service = kubernetes_service_v1.archive.metadata[0].name, port = 7777 }
            "/grafana"    = { service = "grafana", port = 80 }
            "/prometheus" = { service = "prometheus-server", port = 80 }
          }
          content {
            path      = path.key
            path_type = "Prefix"
            backend {
              service {
                name = path.value.service
                port {
                  number = path.value.port
                }
              }
            }
          }
        }
      }
    }
  }
  depends_on = [helm_release.grafana, helm_release.prometheus]
}
