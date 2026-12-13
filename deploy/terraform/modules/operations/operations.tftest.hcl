mock_provider "google" {}
variables {
  project_id   = "isolated-production"
  name_prefix  = "example"
  region       = "europe-west1"
  gateway_name = "example-gateway"
  gateway_url  = "https://example-gateway-123.europe-west1.run.app"
  proxy_names  = ["example-admin", "example-reporting"]
}
run "private_monitoring" {
  command = plan
  assert {
    condition     = try(one(google_monitoring_alert_policy.incident["audit"].conditions).condition_matched_log[0].filter == "resource.type=\"cloud_run_revision\" AND resource.labels.location=\"europe-west1\" AND resource.labels.service_name=\"example-gateway\" AND jsonPayload.error_code=\"audit_incomplete\"", false)
    error_message = "Audit completion failures need an independent gateway alert even when the HTTP response succeeded."
  }
  assert {
    condition     = google_cloud_scheduler_job.ready[0].http_target[0].oidc_token[0].audience == var.gateway_url && google_cloud_scheduler_job.ready[0].http_target[0].uri == "${var.gateway_url}/ready" && google_cloud_run_v2_service_iam_member.ready[0].role == "roles/run.invoker"
    error_message = "Readiness needs an authenticated probe with the service origin audience."
  }
  assert {
    condition     = alltrue([for k in ["catalog", "source", "errors", "latency"] : length(google_monitoring_alert_policy.incident[k].conditions) == 1 && length(google_monitoring_alert_policy.incident[k].documentation[0].content) > 80]) && length(google_monitoring_alert_policy.absent) == 1
    error_message = "Cover both unavailable dependencies, server errors, slow requests and silent probes."
  }
  assert {
    condition     = google_logging_metric.latency.metric_descriptor[0].value_type == "DISTRIBUTION" && strcontains(google_logging_metric.errors.filter, "jsonPayload.status>=500") && contains(keys(google_monitoring_notification_channel.delivery.labels), "topic")
    error_message = "Latency and server errors must be measurable and alerts need a delivery channel."
  }
}
run "no_scheduled_traffic" {
  command = plan
  variables { enable_probes = false }
  assert {
    condition     = length(google_monitoring_alert_policy.absent) == 0 && length(google_cloud_scheduler_job.ready) == 0 && length(google_cloud_run_v2_service_iam_member.ready) == 0
    error_message = "When probes are disabled they must not retain an invoker or alert on missing samples."
  }
}
