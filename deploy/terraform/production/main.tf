terraform {
  required_version = ">= 1.7, < 2.0"
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "~> 8.0"
    }
    time = {
      source  = "hashicorp/time"
      version = "~> 0.13"
    }
  }
  backend "gcs" {
    prefix = "production/services"
  }
}

provider "google" {
  project = var.project_id
  region  = var.region
}

data "google_project" "current" {
  project_id = var.project_id
}

locals {
  gateway_name = "${var.name_prefix}-gateway"
  proxy_names  = { for mode in ["admin", "reporting"] : mode => "${var.name_prefix}-${mode}" }
  # The private gateway must know both origins before the proxies can target it.
  proxy_origins  = { for mode, name in local.proxy_names : mode => "https://${name}-${data.google_project.current.number}.${var.region}.run.app" }
  admin_audience = "https://mlc-admin.invalid/projects/${var.project_id}/locations/${var.region}/services/${local.gateway_name}"
  uri_env        = { for i, id in keys(var.connections) : id => "MONGODB_URI_${i + 1}" }
  gateway_env = merge({
    MLC_ADMIN_PROJECT        = var.project_id
    MLC_ADMIN_DATABASE       = google_firestore_database.catalog.name
    MLC_ADMIN_SECRET         = google_secret_manager_secret.managed.secret_id
    MLC_ADMIN_EMAIL          = google_service_account.identity["proof"].email
    MLC_ADMIN_AUDIENCE       = local.admin_audience
    MLC_HOSTED_LOGIN_ENABLED = "true"
    MLC_MCP_ORIGIN           = local.proxy_origins.reporting
    MLC_ADMIN_ORIGIN         = local.proxy_origins.admin
    GATEWAY_CONNECTIONS = jsonencode([for id, source in var.connections : {
      id        = id
      uriEnv    = local.uri_env[id]
      databases = source.databases
    }])
    }, var.connector_id == null ? {} : {
    MLC_LOOKER_CONNECTOR_ID   = var.connector_id
    MLC_LOOKER_GATEWAY_ORIGIN = local.proxy_origins.reporting
  })
  limits = { cpu = "1", memory = "${var.limits.memory_mib}Mi" }
}

resource "google_project_service" "api" {
  for_each = toset([
    "firestore.googleapis.com", "iam.googleapis.com", "iamcredentials.googleapis.com",
    "iap.googleapis.com", "run.googleapis.com", "secretmanager.googleapis.com",
  ])
  project            = var.project_id
  service            = each.key
  disable_on_destroy = false
}

resource "google_service_account" "identity" {
  for_each     = toset(["gateway", "proof", "admin", "reporting"])
  project      = var.project_id
  account_id   = "${var.name_prefix}-${each.key}"
  display_name = "Mongo Looker Connector ${each.key}"
  depends_on   = [google_project_service.api]
}

resource "google_cloud_run_v2_service" "gateway" {
  project              = var.project_id
  location             = var.region
  name                 = local.gateway_name
  ingress              = "INGRESS_TRAFFIC_ALL"
  invoker_iam_disabled = false
  deletion_protection  = true
  depends_on = [
    google_secret_manager_secret_iam_member.reader,
    google_secret_manager_secret_iam_member.managed_versions,
    time_sleep.catalog_grant,
  ]

  template {
    service_account                  = google_service_account.identity["gateway"].email
    max_instance_request_concurrency = var.limits.concurrency
    timeout                          = "60s"
    scaling {
      min_instance_count = 0
      max_instance_count = var.limits.max_instances
    }
    containers {
      image = var.image_uri
      resources {
        limits   = local.limits
        cpu_idle = true
      }
      dynamic "env" {
        for_each = var.connections
        content {
          name = local.uri_env[env.key]
          value_source {
            secret_key_ref {
              secret  = env.value.secret_id
              version = env.value.version
            }
          }
        }
      }
      dynamic "env" {
        for_each = local.gateway_env
        content {
          name  = env.key
          value = env.value
        }
      }
    }
  }

  lifecycle {
    precondition {
      condition     = startswith(var.image_uri, "${var.region}-docker.pkg.dev/${var.project_id}/")
      error_message = "Use an image from the target project's regional Artifact Registry."
    }
    precondition {
      condition     = alltrue([for source in var.connections : source.secret_id != google_secret_manager_secret.managed.secret_id])
      error_message = "Keep the dedicated managed credential secret separate from all static source secrets."
    }
  }
}

resource "google_cloud_run_v2_service_iam_member" "transport" {
  for_each = local.proxy_names
  project  = var.project_id
  location = var.region
  name     = google_cloud_run_v2_service.gateway.name
  role     = "roles/run.invoker"
  member   = "serviceAccount:${google_service_account.identity[each.key].email}"
}

resource "google_cloud_run_v2_service" "proxy" {
  for_each             = local.proxy_names
  project              = var.project_id
  location             = var.region
  name                 = each.value
  ingress              = "INGRESS_TRAFFIC_ALL"
  iap_enabled          = each.key == "admin"
  invoker_iam_disabled = each.key == "reporting"
  deletion_protection  = true
  depends_on           = [google_cloud_run_v2_service_iam_member.transport]

  template {
    service_account                  = google_service_account.identity[each.key].email
    max_instance_request_concurrency = var.limits.concurrency
    timeout                          = "90s"
    scaling {
      min_instance_count = 0
      max_instance_count = var.limits.max_instances
    }
    containers {
      image = var.image_uri
      # Legacy images reject this command rather than start the combined console publicly.
      args = each.key == "reporting" ? ["serve-reporting"] : null
      env {
        name  = "MLC_HOSTED_MODE"
        value = each.key
      }
      env {
        name  = "MLC_HOSTED_GATEWAY"
        value = google_cloud_run_v2_service.gateway.uri
      }
      resources {
        limits   = local.limits
        cpu_idle = true
      }
    }
  }
}

resource "google_cloud_run_v2_service_iam_binding" "iap" {
  project  = var.project_id
  location = var.region
  name     = google_cloud_run_v2_service.proxy["admin"].name
  role     = "roles/run.invoker"
  members  = ["serviceAccount:service-${data.google_project.current.number}@gcp-sa-iap.iam.gserviceaccount.com"]
}

resource "google_iap_web_cloud_run_service_iam_binding" "workspace" {
  project                = var.project_id
  location               = var.region
  cloud_run_service_name = google_cloud_run_v2_service.proxy["admin"].name
  role                   = "roles/iap.httpsResourceAccessor"
  members                = var.workspace_members
}

# Allow one temporary operator to create or recover the named owner. Neither proxy
# can mint the separate identity proof accepted on the private gateway.
resource "google_service_account_iam_member" "bootstrap" {
  count              = var.bootstrap_operator == null ? 0 : 1
  service_account_id = google_service_account.identity["proof"].name
  role               = "roles/iam.serviceAccountOpenIdTokenCreator"
  member             = var.bootstrap_operator
}

resource "google_cloud_run_v2_service_iam_member" "bootstrap" {
  count    = var.bootstrap_operator == null ? 0 : 1
  project  = var.project_id
  location = var.region
  name     = google_cloud_run_v2_service.gateway.name
  role     = "roles/run.invoker"
  member   = var.bootstrap_operator
}

output "gateway_url" {
  value = google_cloud_run_v2_service.gateway.uri
}

output "admin_origin" {
  value = local.proxy_origins.admin
}

output "reporting_origin" {
  value = local.proxy_origins.reporting
}

output "owner_bootstrap" {
  description = "Private gateway and identity metadata used only during owner creation or recovery."
  value = var.bootstrap_operator == null ? null : {
    project  = var.project_id
    operator = trimprefix(var.bootstrap_operator, "user:")
    gateway  = "https://${local.gateway_name}-${data.google_project.current.number}.${var.region}.run.app"
    proof    = google_service_account.identity["proof"].email
    audience = local.admin_audience
  }
  sensitive = true
}

module "operations" {
  source                = "../modules/operations"
  depends_on            = [google_project_service.api]
  project_id            = var.project_id
  region                = var.region
  name_prefix           = var.name_prefix
  gateway_name          = google_cloud_run_v2_service.gateway.name
  gateway_url           = google_cloud_run_v2_service.gateway.uri
  proxy_names           = toset(values(local.proxy_names))
  enable_probes         = true
  notification_channels = var.notification_channels
}

output "alert_subscription" {
  value = module.operations.alert_subscription
}
