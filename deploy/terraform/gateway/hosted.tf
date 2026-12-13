variable "hosted_console" {
  type        = bool
  default     = false
  nullable    = false
  description = "Deploy separate public reporting and IAM-private administration and enable single-use login tickets on the private admin-enabled gateway."
}

resource "google_service_account" "hosted" {
  count        = var.hosted_console ? 1 : 0
  project      = var.project_id
  account_id   = "mlc-console-web"
  display_name = "Mongo Looker Connector web transport"
  lifecycle {
    precondition {
      condition     = local.admin_enabled
      error_message = "Set admin_members to enable scoped access before enabling the hosted console."
    }
  }
}

resource "google_cloud_run_v2_service_iam_member" "hosted_invoker" {
  count    = var.hosted_console ? 1 : 0
  project  = var.project_id
  location = google_cloud_run_v2_service.gateway.location
  name     = google_cloud_run_v2_service.gateway.name
  role     = "roles/run.invoker"
  member   = "serviceAccount:${google_service_account.hosted[0].email}"
}

resource "google_cloud_run_v2_service" "hosted" {
  count                = var.hosted_console ? 1 : 0
  project              = var.project_id
  location             = var.region
  name                 = "mlc-console"
  ingress              = "INGRESS_TRAFFIC_ALL"
  invoker_iam_disabled = true
  deletion_protection  = true
  depends_on           = [google_cloud_run_v2_service_iam_member.hosted_invoker]

  template {
    service_account                  = google_service_account.hosted[0].email
    max_instance_request_concurrency = 8
    timeout                          = "90s"
    scaling {
      min_instance_count = 0
      max_instance_count = 1
    }
    containers {
      image = var.image_uri
      args  = ["serve-reporting"]
      env {
        name  = "MLC_HOSTED_MODE"
        value = "reporting"
      }
      env {
        name  = "MLC_HOSTED_GATEWAY"
        value = google_cloud_run_v2_service.gateway.uri
      }
      resources {
        limits   = { cpu = "1", memory = "256Mi" }
        cpu_idle = true
      }
    }
  }
}

resource "google_cloud_run_v2_service_iam_binding" "hosted_discovery" {
  count    = var.hosted_console && length(local.admin_members) > 0 ? 1 : 0
  project  = var.project_id
  location = google_cloud_run_v2_service.hosted[0].location
  name     = google_cloud_run_v2_service.hosted[0].name
  role     = google_project_iam_custom_role.console_discovery[0].name
  members  = local.admin_members
}

resource "google_firestore_field" "hosted_login_ttl" {
  count      = var.hosted_console && local.admin_enabled ? 1 : 0
  project    = var.project_id
  database   = google_firestore_database.metadata[0].name
  collection = "hostedLogins"
  field      = "expiresAt"
  ttl_config {}
}

output "hosted_console_url" {
  value = one(google_cloud_run_v2_service.hosted[*].uri)
}

variable "looker_handoff" {
  type = object({
    connector_id   = string
    gateway_origin = string
  })
  default     = null
  description = "Generic Apps Script deployment ID and its registered public HTTPS reporting origin for opening datasets in Looker Studio."
  validation {
    condition = var.looker_handoff == null ? true : (
      can(regex("^[A-Za-z0-9_-]{8,256}$", var.looker_handoff.connector_id)) &&
      can(regex("^https://([a-z0-9]([a-z0-9-]*[a-z0-9])?\\.)+[a-z0-9]([a-z0-9-]*[a-z0-9])?(:[1-9][0-9]{0,4})?$", var.looker_handoff.gateway_origin))
    )
    error_message = "Supply a connector deployment ID and an HTTPS gateway origin with no trailing slash or path."
  }
}

# Keep the existing reporting origin stable for installed connectors. The
# administrative transport has a different runtime identity and requires IAM.
data "google_project" "current" {
  count      = var.hosted_console ? 1 : 0
  project_id = var.project_id
}

resource "google_service_account" "admin" {
  count        = var.hosted_console ? 1 : 0
  project      = var.project_id
  account_id   = "mlc-admin-web"
  display_name = "Mongo Looker Connector private portal"
}

resource "google_cloud_run_v2_service_iam_member" "admin_gateway" {
  count    = var.hosted_console ? 1 : 0
  project  = var.project_id
  location = var.region
  name     = google_cloud_run_v2_service.gateway.name
  role     = "roles/run.invoker"
  member   = "serviceAccount:${google_service_account.admin[0].email}"
}

resource "google_cloud_run_v2_service" "admin" {
  count                = var.hosted_console ? 1 : 0
  project              = var.project_id
  location             = var.region
  name                 = "mlc-admin"
  ingress              = "INGRESS_TRAFFIC_ALL"
  invoker_iam_disabled = false
  deletion_protection  = true
  depends_on           = [google_cloud_run_v2_service_iam_member.admin_gateway]
  template {
    service_account                  = google_service_account.admin[0].email
    max_instance_request_concurrency = 8
    timeout                          = "90s"
    scaling {
      min_instance_count = 0
      max_instance_count = 1
    }
    containers {
      image = var.image_uri
      env {
        name  = "MLC_HOSTED_GATEWAY"
        value = google_cloud_run_v2_service.gateway.uri
      }
      env {
        name  = "MLC_HOSTED_MODE"
        value = "admin"
      }
      resources {
        limits   = { cpu = "1", memory = "256Mi" }
        cpu_idle = true
      }
    }
  }
}

resource "google_cloud_run_v2_service_iam_binding" "admin" {
  for_each = var.hosted_console && length(local.portal_members) > 0 ? toset(["invoke", "discover"]) : toset([])
  project  = var.project_id
  location = var.region
  name     = google_cloud_run_v2_service.admin[0].name
  role     = each.key == "invoke" ? "roles/run.invoker" : google_project_iam_custom_role.console_discovery[0].name
  members  = local.portal_members
}

output "private_admin_url" {
  value = one(google_cloud_run_v2_service.admin[*].uri)
}

variable "portal_members" {
  type        = set(string)
  default     = []
  nullable    = false
  description = "Google user principals allowed to reach the IAM portal for a named workspace login. Does not grant gateway or operator access."
  validation {
    condition     = alltrue([for member in var.portal_members : can(regex("^user:[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+[.][A-Za-z]{2,}$", member))])
    error_message = "Use explicit user principals for private portal access."
  }
}

locals {
  portal_members = setunion(local.admin_members, var.portal_members)
}
