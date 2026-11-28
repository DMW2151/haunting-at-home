variable "name" {
  description = "Name of the cluster and prefix of its node pools."
  type        = string
  default     = "swarm-archive"
}

variable "domain" {
  description = "The domain that serves the archive over HTTPS. Its A record must point at the load balancer, which terraform output address gives."
  type        = string
  default     = "haunting.morespinach.xyz"
}

variable "region" {
  description = "DigitalOcean region. It must offer GPU droplets of gpu_size."
  type        = string
  default     = "nyc2"
}

variable "node_size" {
  description = "Droplet size of the CPU nodes, which run the store, the space, the workers and the observability stack. The default is a basic droplet with 4 shared vCPUs and 8 GB, which every region offers."
  type        = string
  default     = "s-4vcpu-8gb"
}

variable "ha" {
  description = "A highly available control plane, which DigitalOcean bills extra for."
  type        = bool
  default     = false
}

variable "nodes" {
  description = "Nodes in the cluster's CPU pool. Two s-4vcpu-8gb nodes have room for 96 workers and the rest."
  type        = number
  default     = 2
}

variable "gpu_size" {
  description = "Droplet size of the GPU nodes. The default is one H100 with 80 GB, which has room for a slot for each of many workers."
  type        = string
  default     = "gpu-h100x1-80gb"
}

variable "gpus" {
  description = "GPU nodes, each with a llama-server. With 0, there is no GPU pool, and the space keeps serving its finds."
  type        = number
  default     = 0
  validation {
    condition     = var.gpus >= 0
    error_message = "gpus must be 0 or more."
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

variable "model" {
  description = "The GGUF of h2o-lightning-4b that llama-server serves, as a Hugging Face repo:tag. The model card recommends Q8_0."
  type        = string
  default     = "h2oai/h2o-lightning-4b-gguf:Q8_0"
}

variable "workers" {
  description = "Always-on workers asking the model, each with a slot on a GPU. Each worker sends one story at a time, so a GPU needs many workers to stay busy. QUORUM(n, m) needs at least n + m, or 0 to stop."
  type        = number
  default     = 96
}

variable "cpu_workers" {
  description = "Always-on workers asking the model on a CPU node, which judges slowly but costs little. Each has a slot on that node's llama-server. QUORUM(n, m) needs at least n + m, or 0 for no CPU node."
  type        = number
  default     = 3
}

variable "cpu_model" {
  description = "The GGUF of h2o-lightning-4b that the CPU node's llama-server serves. Q4_K_M and three slots fit in an s-4vcpu-8gb node."
  type        = string
  default     = "h2oai/h2o-lightning-4b-gguf:Q4_K_M"
}

variable "n" {
  description = "The n of QUORUM(n, m), which is the number of verdicts asked for first."
  type        = number
  default     = 2
}

variable "m" {
  description = "The m of QUORUM(n, m), which is the number of tiebreak verdicts asked for when the first n disagree."
  type        = number
  default     = 1
}

variable "from" {
  description = "The first year of NewsWire to replay. NewsWire covers 1878 to 1977."
  type        = number
  default     = 1890
}

variable "to" {
  description = "The last year of NewsWire to replay."
  type        = number
  default     = 1965
}

variable "store_gb" {
  description = "Size of the storage shim's volume, which keeps each year's stories as the replay reaches it. All of NewsWire's stories take a few GB."
  type        = number
  default     = 60
}
