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

resource "google_project_service" "script" {
  project            = google_project.connector.project_id
  service            = "script.googleapis.com"
  disable_on_destroy = false
}

output "project_number" {
  description = "Enter this number only in the new gallery script's project settings."
  value       = google_project.connector.number
}
