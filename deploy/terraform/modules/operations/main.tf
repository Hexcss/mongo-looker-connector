terraform {
  required_version = ">= 1.7, < 2.0"
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = ">= 8.0, < 9.0"
    }
  }
}

variable "project_id" { type = string }
variable "region" { type = string }
variable "gateway_name" { type = string }
variable "gateway_url" { type = string }
variable "proxy_names" { type = set(string) }
variable "name_prefix" {
  type = string
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,16}[a-z0-9]$", var.name_prefix))
    error_message = "Choose a unique 3–18 character service prefix."
  }
}
variable "enable_probes" {
  type    = bool
  default = true
}
variable "notification_channels" {
  type        = set(string)
  default     = []
  description = "Additional existing Monitoring channel resource names, for example a verified on-call integration."
}
data "google_project" "project" {
  project_id = var.project_id
}

resource "google_project_service" "api" {
  for_each           = toset(concat(["pubsub.googleapis.com", "monitoring.googleapis.com", "logging.googleapis.com"], var.enable_probes ? ["cloudscheduler.googleapis.com"] : []))
  project            = var.project_id
  service            = each.value
  disable_on_destroy = false
}

resource "google_pubsub_topic" "alerts" {
  project    = var.project_id
  name       = "${var.name_prefix}-alerts"
  depends_on = [google_project_service.api]
}

resource "google_pubsub_subscription" "alerts" {
  project                    = var.project_id
  name                       = "${var.name_prefix}-incidents"
  topic                      = google_pubsub_topic.alerts.id
  message_retention_duration = "604800s"
  expiration_policy { ttl = "" }
}

resource "google_monitoring_notification_channel" "delivery" {
  project      = var.project_id
  display_name = "${var.name_prefix} incident queue"
  type         = "pubsub"
  labels       = { topic = google_pubsub_topic.alerts.id }
}

# The first Pub/Sub notification channel provisions the notification agent.
resource "google_pubsub_topic_iam_member" "publisher" {
  project    = var.project_id
  topic      = google_pubsub_topic.alerts.name
  role       = "roles/pubsub.publisher"
  member     = "serviceAccount:service-${data.google_project.project.number}@gcp-sa-monitoring-notification.iam.gserviceaccount.com"
  depends_on = [google_monitoring_notification_channel.delivery]
}

locals {
  services = sort(tolist(setunion(var.proxy_names, [var.gateway_name])))
  selector = join(" OR ", [for s in local.services : "resource.labels.service_name=${jsonencode(s)}"])
  regional = "resource.type=\"cloud_run_revision\" AND resource.labels.location=${jsonencode(var.region)}"
  requests = "${local.regional} AND (${local.selector}) AND jsonPayload.message=\"HTTP request\""
  channels = concat([google_monitoring_notification_channel.delivery.name], sort(tolist(var.notification_channels)))
  failures = {
    audit = {
      scope  = "${local.regional} AND resource.labels.service_name=${jsonencode(var.gateway_name)}"
      query  = "jsonPayload.error_code=\"audit_incomplete\""
      remedy = "Reconcile pending audit entries by request ID against current state and gateway logs. Check catalog writes and preserve evidence. Do not retry the original change automatically."
    }
    catalog = {
      query  = "jsonPayload.error_code=\"catalog_unavailable\""
      remedy = "Check GET /ready with an invoker identity. Verify catalog availability, IAM and database name. Restore access, then confirm readiness and a known report before closing."
    }
    source = {
      query  = "jsonPayload.error_code=\"source_unavailable\""
      remedy = "Find the failed connection test by request ID in Cloud Logging using the operator's test result. Check network, TLS and the pinned URI. Retest the source and verify an unrelated report."
    }
    latency = {
      query  = "jsonPayload.duration_ms>=5000"
      remedy = "Compare latency by Cloud Run service and revision. Correlate request IDs and check database plans with Explain. Revert a regressed image and repeat the filtered report."
    }
    errors = {
      query  = "jsonPayload.status>=500 AND NOT (jsonPayload.error_code=\"catalog_unavailable\" OR jsonPayload.error_code=\"source_unavailable\")"
      remedy = "Correlate the request ID across the proxy and gateway. Check catalog readiness, test the affected source, then verify the last healthy revision before rolling back."
    }
  }
}

resource "google_logging_metric" "errors" {
  project     = var.project_id
  name        = "${var.name_prefix}/server_errors"
  filter      = "${local.requests} AND jsonPayload.status>=500"
  description = "HTTP 5xx responses per Cloud Run service, including dependency checks."
  depends_on  = [google_project_service.api]
}

resource "google_logging_metric" "latency" {
  project     = var.project_id
  name        = "${var.name_prefix}/request_latency"
  filter      = "${local.requests} AND jsonPayload.duration_ms>=0"
  description = "HTTP request duration by service without customer-defined metric labels."
  metric_descriptor {
    metric_kind = "DELTA"
    value_type  = "DISTRIBUTION"
    unit        = "ms"
  }
  value_extractor = "EXTRACT(jsonPayload.duration_ms)"
  bucket_options {
    explicit_buckets { bounds = [1, 5, 10, 25, 50, 100, 250, 500, 1000, 2000, 5000, 10000, 15000, 30000] }
  }
  depends_on = [google_project_service.api]
}

resource "google_monitoring_alert_policy" "incident" {
  for_each              = local.failures
  project               = var.project_id
  display_name          = "${var.name_prefix} / ${each.key}"
  combiner              = "OR"
  notification_channels = local.channels
  documentation {
    content   = "${each.value.remedy}\n\n[Operations guide](https://github.com/Hexcss/mongo-looker-connector/blob/master/docs/operations.md)"
    mime_type = "text/markdown"
  }
  conditions {
    display_name = each.key
    condition_matched_log {
      filter = "${try(each.value.scope, local.requests)} AND ${each.value.query}"
    }
  }
  alert_strategy {
    notification_rate_limit { period = "300s" }
    auto_close = "1800s"
  }
  depends_on = [google_pubsub_topic_iam_member.publisher, google_pubsub_subscription.alerts]
}

output "alert_subscription" {
  value = google_pubsub_subscription.alerts.name
}
