terraform {
  required_version = ">= 1.7, < 2.0"
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "~> 8.0"
    }
  }
  backend "gcs" {
    prefix = "publisher/website"
  }
}

provider "google" {
  project = var.project_id
  region  = var.region
}

variable "project_id" { type = string }
variable "region" { type = string }
variable "hostname" {
  type = string
  validation {
    condition     = can(regex("^([a-z0-9][a-z0-9-]*\\.){2,}[a-z]{2,}$", var.hostname))
    error_message = "Use a dedicated DNS hostname under a domain you own."
  }
}
variable "image_uri" {
  type = string
  validation {
    condition     = can(regex("/website@sha256:[a-f0-9]{64}$", var.image_uri))
    error_message = "Pin the website image by digest."
  }
}
variable "publisher" { type = string }
variable "support" {
  type      = string
  sensitive = true
}
variable "dns_project" { type = string }
variable "dns_zone" { type = string }
variable "publish_dns" {
  description = "Enable only after reviewing the mapping and checking for existing records."
  type        = bool
  default     = false
}
variable "policy_date" {
  description = "Leave empty until the publisher has approved the policy text and live enrollment."
  type        = string
  default     = ""
  validation {
    condition     = var.policy_date == "" || can(formatdate("YYYY-MM-DD", "${var.policy_date}T00:00:00Z"))
    error_message = "Use the effective policy date in YYYY-MM-DD format."
  }
}
variable "connector_id" {
  type    = string
  default = ""
  validation {
    condition     = var.connector_id == "" || can(regex("^[A-Za-z0-9_-]{20,256}$", var.connector_id))
    error_message = "Use the public versioned deployment ID only."
  }
}

resource "google_service_account" "site" {
  account_id   = "mlc-publisher-site"
  display_name = "MongoDB Reporting public website"
}

# A separate bucket even for the sandbox. Never reuse Terraform state or a gateway catalog.
resource "google_storage_bucket" "registry" {
  name                        = "${var.project_id}-mlc-registrations"
  location                    = var.region
  uniform_bucket_level_access = true
  public_access_prevention    = "enforced"
  force_destroy               = false
}

resource "google_project_iam_custom_role" "request" {
  count       = var.policy_date != "" ? 1 : 0
  role_id     = "mlcWebsiteRequest"
  title       = "Create gateway requests"
  permissions = ["storage.objects.create"]
}

resource "google_project_iam_custom_role" "status" {
  count       = var.policy_date != "" ? 1 : 0
  role_id     = "mlcWebsiteStatus"
  title       = "Read individual gateway requests and decisions"
  permissions = ["storage.objects.get"]
}

resource "google_storage_bucket_iam_member" "request" {
  count  = var.policy_date != "" ? 1 : 0
  bucket = google_storage_bucket.registry.name
  member = "serviceAccount:${google_service_account.site.email}"
  role   = google_project_iam_custom_role.request[0].name
  condition {
    title      = "create_requests_only"
    expression = "resource.name.startsWith('projects/_/buckets/${google_storage_bucket.registry.name}/objects/requests/')"
  }
}

resource "google_storage_bucket_iam_member" "status" {
  count  = var.policy_date != "" ? 1 : 0
  bucket = google_storage_bucket.registry.name
  member = "serviceAccount:${google_service_account.site.email}"
  role   = google_project_iam_custom_role.status[0].name
}

resource "google_cloud_run_v2_service" "site" {
  name                 = "mlc-website"
  location             = var.region
  deletion_protection  = false
  invoker_iam_disabled = true
  template {
    service_account                  = google_service_account.site.email
    max_instance_request_concurrency = 16
    timeout                          = "20s"
    scaling {
      max_instance_count = 2
    }
    containers {
      image = var.image_uri
      resources {
        limits   = { cpu = "1", memory = "256Mi" }
        cpu_idle = true
      }
      env {
        name  = "SITE_ORIGIN"
        value = "https://${var.hostname}"
      }
      env {
        name  = "SITE_PUBLISHER"
        value = var.publisher
      }
      env {
        name  = "SITE_SUPPORT"
        value = var.support
      }
      env {
        name  = "SITE_POLICY_DATE"
        value = var.policy_date
      }
      env {
        name  = "SITE_CONNECTOR_ID"
        value = var.connector_id
      }
      env {
        name  = "REGISTRY_BUCKET"
        value = google_storage_bucket.registry.name
      }
    }
  }
  lifecycle {
    precondition {
      condition     = var.connector_id == "" || var.policy_date != ""
      error_message = "Do not link a public connector from the preview."
    }
  }
}

resource "google_cloud_run_domain_mapping" "site" {
  location = var.region
  name     = var.hostname
  metadata { namespace = var.project_id }
  spec { route_name = google_cloud_run_v2_service.site.name }
}
resource "google_dns_record_set" "site" {
  count        = var.publish_dns ? 1 : 0
  project      = var.dns_project
  managed_zone = var.dns_zone
  name         = "${var.hostname}."
  type         = "CNAME"
  ttl          = 300
  rrdatas      = [google_cloud_run_domain_mapping.site.status[0].resource_records[0].rrdata]
  lifecycle {
    precondition {
      condition     = google_cloud_run_domain_mapping.site.status[0].resource_records[0].type == "CNAME"
      error_message = "Expected a subdomain mapping to one CNAME."
    }
  }
}

output "origin" { value = "https://${var.hostname}" }
output "mapping" { value = google_cloud_run_domain_mapping.site.status[0].resource_records }
output "service_url" { value = google_cloud_run_v2_service.site.uri }
output "registry" { value = google_storage_bucket.registry.name }
