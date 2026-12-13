variable "project_id" {
  type     = string
  nullable = false
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{4,28}[a-z0-9]$", var.project_id))
    error_message = "Use the production project ID."
  }
}

variable "region" {
  type     = string
  nullable = false
  validation {
    condition     = can(regex("^[a-z]+-[a-z]+[1-9][0-9]*$", var.region))
    error_message = "Use a Google Cloud region available to Cloud Run and Firestore."
  }
}

variable "name_prefix" {
  type     = string
  default  = "mlc-prod"
  nullable = false
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,14}[a-z0-9]$", var.name_prefix))
    error_message = "Use a lowercase prefix of 3 to 16 characters for service names and identities."
  }
}

variable "image_uri" {
  type     = string
  nullable = false
  validation {
    condition     = can(regex("^[a-z0-9-]+-docker[.]pkg[.]dev/[a-z0-9-]+/[a-z0-9-]+/[a-z0-9._/-]+@sha256:[a-f0-9]{64}$", var.image_uri))
    error_message = "Provide an Artifact Registry image URI pinned by digest."
  }
}

variable "connections" {
  type = map(object({
    secret_id = string
    version   = string
    databases = map(set(string))
  }))
  nullable = false
  validation {
    condition = length(var.connections) > 0 && alltrue([for id, source in var.connections :
      can(regex("^[A-Za-z0-9_-]{1,64}$", id)) &&
      can(regex("^[A-Za-z0-9_-]{1,255}$", source.secret_id)) &&
      can(regex("^[1-9][0-9]*$", source.version)) &&
      length(source.databases) > 0 && alltrue([for db, names in source.databases :
        length(names) > 0 && alltrue([for name in concat([db], tolist(names)) :
          name != "" && name == trimspace(name) && !strcontains(name, "\u0000")
        ])
      ])
    ])
    error_message = "Configure at least one source with a valid ID, same-project secret, positive numeric version, databases and collections."
  }
}

variable "workspace_members" {
  description = "Google users and groups allowed through IAP. Each user also needs a workspace account."
  type        = set(string)
  nullable    = false
  validation {
    condition     = length(var.workspace_members) > 0 && alltrue([for m in var.workspace_members : can(regex("^(user|group):[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+[.][A-Za-z]{2,}$", m))])
    error_message = "Specify individual Google users or groups for the IAP allowlist."
  }
}

variable "bootstrap_operator" {
  description = "One temporary Google user principal for primary owner creation or recovery. Set to null immediately afterwards."
  type        = string
  default     = null
  validation {
    condition     = var.bootstrap_operator == null || can(regex("^user:[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+[.][A-Za-z]{2,}$", var.bootstrap_operator))
    error_message = "Set a single user:email principal or leave bootstrap closed."
  }
}

variable "connector_id" {
  description = "Optional Apps Script deployment ID registered for the reporting origin."
  type        = string
  default     = null
  validation {
    condition     = var.connector_id == null || can(regex("^[A-Za-z0-9_-]{8,256}$", var.connector_id))
    error_message = "Supply a connector deployment ID."
  }
}

variable "limits" {
  description = "Per-service revision limits for one vCPU per instance."
  type = object({
    max_instances = number
    concurrency   = number
    memory_mib    = number
  })
  nullable = false
  validation {
    condition = alltrue([
      for v in values(var.limits) : floor(v) == v && v > 0
    ]) && var.limits.max_instances <= 100 && var.limits.concurrency <= 1000 && var.limits.memory_mib >= 512 && var.limits.memory_mib <= 4096
    error_message = "Use integer limits of 1–100 instances, 1–1000 concurrent requests and 512–4096 MiB per instance."
  }
}

variable "notification_channels" {
  description = "Verified Monitoring channel resource names for the on-call team, in addition to the incident queue."
  type        = set(string)
  default     = []
  nullable    = false
}
