resource "google_firestore_field" "audit_ttl" {
  count      = local.admin_enabled ? 1 : 0
  project    = var.project_id
  database   = google_firestore_database.metadata[0].name
  collection = "auditEvents"
  field      = "expiresAt"
  ttl_config {}
}

module "operations" {
  count        = local.admin_enabled ? 1 : 0
  source       = "../modules/operations"
  project_id   = var.project_id
  region       = var.region
  name_prefix  = "mlc-sandbox"
  gateway_name = google_cloud_run_v2_service.gateway.name
  gateway_url  = google_cloud_run_v2_service.gateway.uri
  # The isolated, optional drill can exercise alerts without disrupting reports.
  proxy_names = concat(google_cloud_run_v2_service.hosted[*].name, google_cloud_run_v2_service.admin[*].name, ["mlc-rehearsal-gateway"])
}

output "alert_subscription" {
  value = one(module.operations[*].alert_subscription)
}
