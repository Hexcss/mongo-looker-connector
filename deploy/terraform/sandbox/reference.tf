resource "google_firestore_database" "reference" {
  project                             = var.project_id
  name                                = "mlc-reference"
  location_id                         = var.region
  type                                = "FIRESTORE_NATIVE"
  database_edition                    = "ENTERPRISE"
  firestore_data_access_mode          = "DATA_ACCESS_MODE_DISABLED"
  mongodb_compatible_data_access_mode = "DATA_ACCESS_MODE_ENABLED"
  delete_protection_state             = "DELETE_PROTECTION_ENABLED"
  deletion_policy                     = "PREVENT"
  depends_on                          = [google_project_service.sandbox["firestore.googleapis.com"]]
}

resource "google_project_iam_member" "reference_reader" {
  project = var.project_id
  role    = "roles/datastore.viewer"
  member  = "serviceAccount:${google_service_account.gateway.email}"

  condition {
    title      = "read-mlc-reference-database"
    expression = "resource.name == 'projects/${var.project_id}/databases/${google_firestore_database.reference.name}'"
  }
  depends_on = [google_project_service.sandbox["cloudresourcemanager.googleapis.com"]]
}

output "reference_database" {
  value = google_firestore_database.reference.name
}

output "reference_mongodb_uri" {
  value = "mongodb://${google_firestore_database.reference.uid}.${var.region}.firestore.goog:443/${google_firestore_database.reference.name}?loadBalanced=true&tls=true&retryWrites=false&authMechanism=MONGODB-OIDC&authMechanismProperties=ENVIRONMENT:gcp,TOKEN_RESOURCE:FIRESTORE"
}
