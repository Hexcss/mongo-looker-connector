resource "google_firestore_database" "catalog" {
  project                           = var.project_id
  name                              = "${var.name_prefix}-catalog"
  location_id                       = var.region
  type                              = "FIRESTORE_NATIVE"
  database_edition                  = "STANDARD"
  point_in_time_recovery_enablement = "POINT_IN_TIME_RECOVERY_ENABLED"
  delete_protection_state           = "DELETE_PROTECTION_ENABLED"
  deletion_policy                   = "PREVENT"
  depends_on                        = [google_project_service.api]
  lifecycle {
    prevent_destroy = true
  }
}

resource "google_firestore_field" "ttl" {
  for_each   = toset(["queryDrafts", "hostedLogins", "auditEvents"])
  project    = var.project_id
  database   = google_firestore_database.catalog.name
  collection = each.key
  field      = "expiresAt"
  ttl_config {}
}

resource "google_project_iam_member" "metadata_writer" {
  project = var.project_id
  role    = "roles/datastore.user"
  member  = "serviceAccount:${google_service_account.identity["gateway"].email}"
  condition {
    title      = "${var.name_prefix}-catalog-only"
    expression = "resource.name == 'projects/${var.project_id}/databases/${google_firestore_database.catalog.name}'"
  }
}

# Firestore can intermittently deny a newly granted writer. Wait once per
# grant before starting Cloud Run, leaving ordinary image rollouts unaffected.
resource "time_sleep" "catalog_grant" {
  create_duration = "210s"
  depends_on      = [google_project_iam_member.metadata_writer]

  lifecycle {
    replace_triggered_by = [google_project_iam_member.metadata_writer]
  }
}

resource "google_secret_manager_secret_iam_member" "reader" {
  for_each  = toset([for c in var.connections : c.secret_id])
  project   = var.project_id
  secret_id = each.key
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${google_service_account.identity["gateway"].email}"
}

resource "google_secret_manager_secret" "managed" {
  project             = var.project_id
  secret_id           = "${var.name_prefix}-managed-connections"
  deletion_protection = true
  depends_on          = [google_project_service.api]
  replication {
    auto {}
  }
  lifecycle {
    prevent_destroy = true
  }
}

resource "google_project_iam_custom_role" "managed_versions" {
  project = var.project_id
  role_id = "${replace(var.name_prefix, "-", "_")}_managed_versions"
  title   = "Mongo Looker Connector managed credential versions"
  permissions = [
    "secretmanager.versions.access",
    "secretmanager.versions.add",
    "secretmanager.versions.destroy",
    "secretmanager.versions.list",
  ]
  depends_on = [google_project_service.api]
}

resource "google_secret_manager_secret_iam_member" "managed_versions" {
  project   = var.project_id
  secret_id = google_secret_manager_secret.managed.id
  role      = google_project_iam_custom_role.managed_versions.name
  member    = "serviceAccount:${google_service_account.identity["gateway"].email}"
}
