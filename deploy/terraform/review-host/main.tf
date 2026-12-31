terraform {
  required_version = ">= 1.7, < 2.0"
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "~> 8.0"
    }
  }
  backend "gcs" {
    prefix = "publisher/review-host"
  }
}

provider "google" {
  project = var.project_id
  region  = var.region
}

variable "project_id" { type = string }
variable "region" { type = string }
variable "dns_project" { type = string }
variable "dns_zone" { type = string }
variable "reporting_hostname" {
  type = string
  validation {
    condition     = length(var.reporting_hostname) <= 248 && can(regex("^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\\.){2,}[a-z]{2,63}$", var.reporting_hostname))
    error_message = "Use a dedicated lowercase reporting hostname without a port, path or trailing dot."
  }
}
variable "publish_reporting_dns" {
  type    = bool
  default = false
}
variable "proof" {
  type    = string
  default = ""
  validation {
    condition     = var.proof == "" || can(regex("^mlc-reporting-v1=[0-9a-f]{64}$", var.proof))
    error_message = "Provide only the public TXT value from the registration page."
  }
}

data "google_cloud_run_v2_service" "reporting" {
  location = var.region
  name     = "mlc-console"
}

resource "google_cloud_run_domain_mapping" "reporting" {
  location = var.region
  name     = var.reporting_hostname
  metadata { namespace = var.project_id }
  spec { route_name = data.google_cloud_run_v2_service.reporting.name }
  lifecycle {
    precondition {
      condition = try(
        data.google_cloud_run_v2_service.reporting.invoker_iam_disabled &&
        one(data.google_cloud_run_v2_service.reporting.template[0].containers[0].args) == "serve-reporting" &&
        one([for e in data.google_cloud_run_v2_service.reporting.template[0].containers[0].env : e.value if e.name == "MLC_HOSTED_MODE"]) == "reporting",
        false
      )
      error_message = "Only the sandbox's public reporting service may receive this hostname."
    }
  }
}

resource "google_dns_record_set" "reporting" {
  count        = var.publish_reporting_dns ? 1 : 0
  project      = var.dns_project
  managed_zone = var.dns_zone
  name         = "${var.reporting_hostname}."
  type         = "CNAME"
  ttl          = 300
  rrdatas      = [one(google_cloud_run_domain_mapping.reporting.status[0].resource_records).rrdata]
  lifecycle {
    precondition {
      condition     = one(google_cloud_run_domain_mapping.reporting.status[0].resource_records).type == "CNAME"
      error_message = "Expected one Google Cloud Run subdomain mapping."
    }
  }
}

resource "google_dns_record_set" "proof" {
  count        = var.proof == "" ? 0 : 1
  project      = var.dns_project
  managed_zone = var.dns_zone
  name         = "_mlc.${var.reporting_hostname}."
  type         = "TXT"
  ttl          = 300
  rrdatas      = ["\"${var.proof}\""]
  lifecycle {
    precondition {
      condition     = var.publish_reporting_dns
      error_message = "Review the mapping and enable the reporting CNAME before publishing its public proof."
    }
  }
}

output "mapping" { value = google_cloud_run_domain_mapping.reporting.status[0].resource_records }
output "origin" { value = "https://${var.reporting_hostname}" }
