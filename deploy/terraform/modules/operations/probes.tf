resource "google_service_account" "ready" {
  count        = var.enable_probes ? 1 : 0
  project      = var.project_id
  account_id   = "${var.name_prefix}-probe"
  display_name = "Private catalog readiness probe"
  depends_on   = [google_project_service.api]
}

resource "google_cloud_run_v2_service_iam_member" "ready" {
  count    = var.enable_probes ? 1 : 0
  project  = var.project_id
  location = var.region
  name     = var.gateway_name
  role     = "roles/run.invoker"
  member   = "serviceAccount:${google_service_account.ready[0].email}"
}

resource "google_cloud_scheduler_job" "ready" {
  count            = var.enable_probes ? 1 : 0
  project          = var.project_id
  region           = var.region
  name             = "${var.name_prefix}-readiness"
  schedule         = "*/5 * * * *"
  time_zone        = "Etc/UTC"
  attempt_deadline = "30s"
  http_target {
    uri         = "${var.gateway_url}/ready"
    http_method = "GET"
    oidc_token {
      audience              = var.gateway_url
      service_account_email = google_service_account.ready[0].email
    }
  }
  depends_on = [google_cloud_run_v2_service_iam_member.ready, google_monitoring_alert_policy.absent]
}

resource "google_logging_metric" "ready" {
  count      = var.enable_probes ? 1 : 0
  project    = var.project_id
  name       = "${var.name_prefix}/ready"
  filter     = "${local.requests} AND resource.labels.service_name=${jsonencode(var.gateway_name)} AND jsonPayload.route=\"GET /ready\" AND jsonPayload.status=200"
  depends_on = [google_project_service.api]
}

resource "google_monitoring_alert_policy" "absent" {
  count                 = var.enable_probes ? 1 : 0
  project               = var.project_id
  display_name          = "${var.name_prefix} / missing readiness"
  combiner              = "OR"
  notification_channels = local.channels
  documentation {
    content   = "No successful readiness probe in 15 minutes. Check Cloud Scheduler executions, Cloud Run IAM, container startup logs and catalog access. Run the authenticated probe manually after recovery."
    mime_type = "text/markdown"
  }
  conditions {
    display_name = "Missing readiness"
    condition_absent {
      filter   = "resource.type=\"cloud_run_revision\" AND metric.type=\"logging.googleapis.com/user/${google_logging_metric.ready[0].name}\""
      duration = "900s"
      aggregations {
        alignment_period     = "300s"
        per_series_aligner   = "ALIGN_SUM"
        cross_series_reducer = "REDUCE_SUM"
      }
    }
  }
  depends_on = [google_pubsub_topic_iam_member.publisher, google_pubsub_subscription.alerts]
}
