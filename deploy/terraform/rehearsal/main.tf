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
    prefix = "sandbox/operations-rehearsal"
  }
}

variable "project_id" { type = string }
variable "region" {
  type    = string
  default = "europe-west1"
}
variable "admin_members" {
  type     = set(string)
  nullable = false
  validation {
    condition     = length(var.admin_members) > 0 && alltrue([for m in var.admin_members : can(regex("^user:[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+[.][A-Za-z]{2,}$", m))])
    error_message = "Grant rehearsal access only to individual operators."
  }
}
variable "image_uri" {
  type     = string
  nullable = false
  validation {
    condition     = can(regex("^[a-z0-9-]+-docker[.]pkg[.]dev/[a-z0-9-]+/[a-z0-9-]+/[a-z0-9._/-]+@sha256:[a-f0-9]{64}$", var.image_uri))
    error_message = "Use an image pinned by digest."
  }
}
variable "catalog_unavailable" {
  description = "Point the rehearsal gateway at an unavailable database without changing the catalog or its IAM permissions."
  type        = bool
  default     = false
  nullable    = false
}

provider "google" {
  project = var.project_id
  region  = var.region
}

data "terraform_remote_state" "sandbox" {
  backend = "gcs"
  config = {
    bucket = "${var.project_id}-tfstate"
    prefix = "sandbox/foundation"
  }
}

locals {
  fixture      = data.terraform_remote_state.sandbox.outputs
  gateway_name = "mlc-rehearsal-gateway"
  gateway_env = merge({
    MLC_ADMIN_PROJECT        = var.project_id
    MLC_ADMIN_DATABASE       = var.catalog_unavailable ? "mlc-rehearsal-unavailable" : google_firestore_database.catalog.name
    MLC_ADMIN_SECRET         = google_secret_manager_secret.managed.secret_id
    MLC_ADMIN_EMAIL          = google_service_account.identity["login"].email
    MLC_ADMIN_AUDIENCE       = "https://mlc-admin.invalid/projects/${var.project_id}/locations/${var.region}/services/${local.gateway_name}"
    MLC_HOSTED_LOGIN_ENABLED = "true"
    MONGODB_URI              = local.fixture.mongodb_uri
    GATEWAY_CONNECTIONS = jsonencode([{
      id        = "demo"
      uriEnv    = "MONGODB_URI"
      databases = { (local.fixture.database) = ["orders", "shipping_zones"] }
    }])
  }, var.catalog_unavailable ? { MLC_REHEARSAL_CATALOG_OUTAGE = "true" } : {})
}

resource "google_service_account" "identity" {
  for_each     = toset(["gateway", "login", "console"])
  project      = var.project_id
  account_id   = "mlc-rehearsal-${each.key}"
  display_name = "Disposable rehearsal ${each.key}"
}

resource "google_service_account_iam_binding" "proof" {
  service_account_id = google_service_account.identity["login"].name
  role               = "roles/iam.serviceAccountOpenIdTokenCreator"
  members            = var.admin_members
}

resource "google_firestore_database" "catalog" {
  project                 = var.project_id
  name                    = "mlc-rehearsal"
  location_id             = var.region
  type                    = "FIRESTORE_NATIVE"
  database_edition        = "STANDARD"
  delete_protection_state = "DELETE_PROTECTION_DISABLED"
  deletion_policy         = "DELETE"
}

resource "google_project_iam_member" "writer" {
  project = var.project_id
  role    = "roles/datastore.user"
  member  = "serviceAccount:${google_service_account.identity["gateway"].email}"
  condition {
    title      = "write-mlc-rehearsal-only"
    expression = "resource.name == 'projects/${var.project_id}/databases/${google_firestore_database.catalog.name}'"
  }
}

# Firestore can intermittently deny a newly granted writer. Wait once per
# grant before starting Cloud Run, leaving ordinary image rollouts unaffected.
resource "time_sleep" "catalog_grant" {
  create_duration = "210s"
  depends_on      = [google_project_iam_member.writer]

  lifecycle {
    replace_triggered_by = [google_project_iam_member.writer]
  }
}

resource "google_project_iam_member" "fixture" {
  project = var.project_id
  role    = "roles/datastore.viewer"
  member  = "serviceAccount:${google_service_account.identity["gateway"].email}"
  condition {
    title      = "read-mlc-rehearsal-fixture"
    expression = "resource.name == 'projects/${var.project_id}/databases/${local.fixture.database}'"
  }
}

resource "google_secret_manager_secret" "managed" {
  project             = var.project_id
  secret_id           = "mlc-rehearsal-secrets"
  deletion_protection = false
  replication {
    auto {}
  }
}

# Reuse the sandbox's version-only custom role on the disposable secret only.
resource "google_secret_manager_secret_iam_member" "managed" {
  project   = var.project_id
  secret_id = google_secret_manager_secret.managed.id
  role      = "projects/${var.project_id}/roles/mlcManagedConnectionVersions"
  member    = "serviceAccount:${google_service_account.identity["gateway"].email}"
}

resource "google_cloud_run_v2_service" "gateway" {
  project              = var.project_id
  location             = var.region
  name                 = local.gateway_name
  invoker_iam_disabled = false
  deletion_protection  = false
  depends_on = [
    time_sleep.catalog_grant, google_project_iam_member.fixture,
    google_secret_manager_secret_iam_member.managed,
  ]
  template {
    service_account                  = google_service_account.identity["gateway"].email
    max_instance_request_concurrency = 4
    timeout                          = "60s"
    scaling {
      max_instance_count = 1
    }
    containers {
      image = var.image_uri
      resources {
        limits   = { cpu = "1", memory = "512Mi" }
        cpu_idle = true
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
      condition     = startswith(var.image_uri, "${local.fixture.registry}/")
      error_message = "Use an image in the configured sandbox registry."
    }
  }
}

resource "google_cloud_run_v2_service_iam_binding" "gateway" {
  project  = var.project_id
  location = var.region
  name     = google_cloud_run_v2_service.gateway.name
  role     = "roles/run.invoker"
  members  = setunion(var.admin_members, ["serviceAccount:${google_service_account.identity["console"].email}"])
}

resource "google_cloud_run_v2_service" "hosted" {
  project              = var.project_id
  location             = var.region
  name                 = "mlc-rehearsal-console"
  invoker_iam_disabled = false
  deletion_protection  = false
  depends_on           = [google_cloud_run_v2_service_iam_binding.gateway]
  template {
    service_account                  = google_service_account.identity["console"].email
    max_instance_request_concurrency = 4
    timeout                          = "90s"
    scaling {
      max_instance_count = 1
    }
    containers {
      image = var.image_uri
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

resource "google_cloud_run_v2_service_iam_binding" "console" {
  project  = var.project_id
  location = var.region
  name     = google_cloud_run_v2_service.hosted.name
  role     = "roles/run.invoker"
  members  = var.admin_members
}

output "service_url" {
  value = google_cloud_run_v2_service.gateway.uri
}

output "hosted_console_url" {
  value = google_cloud_run_v2_service.hosted.uri
}

output "admin_email" {
  value = local.gateway_env.MLC_ADMIN_EMAIL
}

output "admin_audience" {
  value = local.gateway_env.MLC_ADMIN_AUDIENCE
}
