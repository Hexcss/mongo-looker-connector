terraform {
  required_version = ">= 1.7, < 2.0"
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "~> 8.0"
    }
  }
  backend "gcs" {
    prefix = "publisher/connector"
  }
}

provider "google" {
  project = var.project_id
}

variable "project_id" {
  type        = string
  description = "Existing publisher project used by with-account for Terraform state."
}

variable "connector_project_id" {
  type        = string
  description = "Globally unique ID for a new standard Cloud project dedicated to the gallery connector."
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{4,28}[a-z0-9]$", var.connector_project_id))
    error_message = "Use a Google Cloud project ID of 6 to 30 lowercase letters, digits and hyphens."
  }
}

variable "project_iam_admins" {
  description = "Optional Google Account emails keyed by stable, non-identifying labels. Grants project IAM administration on the connector only."
  type        = map(string)
  default     = {}
  sensitive   = true
  nullable    = false

  validation {
    condition = alltrue([
      for label, email in var.project_iam_admins :
      can(regex("^[a-z][a-z0-9_-]*$", label)) &&
      can(regex("^[^@:\\s]+@[^@:\\s]+[.][^@:\\s]+$", email))
    ])
    error_message = "Use simple lowercase labels and individual Google Account email addresses without IAM prefixes."
  }

  validation {
    condition     = length(distinct([for email in var.project_iam_admins : try(lower(email), null)])) == length(var.project_iam_admins)
    error_message = "Each account must have a single stable label."
  }
}

# Changing this project would invalidate consent for existing users.
resource "google_project" "connector" {
  project_id      = var.connector_project_id
  name            = "MongoDB Reporting"
  deletion_policy = "PREVENT"

  lifecycle {
    prevent_destroy = true
    precondition {
      condition     = var.connector_project_id != var.project_id
      error_message = "Choose a new project ID separate from the publisher's infrastructure."
    }
  }
}

# Manage each grant independently so other project members keep their roles.
resource "google_project_iam_member" "admin" {
  for_each = nonsensitive(toset(keys(var.project_iam_admins)))
  project  = google_project.connector.project_id
  role     = "roles/resourcemanager.projectIamAdmin"
  member   = "user:${lower(var.project_iam_admins[each.key])}"
}

resource "google_project_service" "script" {
  project            = google_project.connector.project_id
  service            = "script.googleapis.com"
  disable_on_destroy = false
}

output "project_number" {
  description = "Enter this number only in the new gallery script's project settings."
  value       = google_project.connector.number
}
