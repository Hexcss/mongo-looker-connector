mock_provider "google" {}

variables {
  project_id = "example-project"
}

run "dedicated_read_only_reference" {
  command = plan
  override_resource {
    target          = google_service_account.gateway
    override_during = plan
    values = {
      email = "gateway@example-project.iam.gserviceaccount.com"
    }
  }
  assert {
    condition = (
      google_firestore_database.reference.name == "mlc-reference" &&
      google_firestore_database.reference.database_edition == "ENTERPRISE" &&
      google_firestore_database.reference.mongodb_compatible_data_access_mode == "DATA_ACCESS_MODE_ENABLED" &&
      google_firestore_database.reference.delete_protection_state == "DELETE_PROTECTION_ENABLED" &&
      google_project_iam_member.reference_reader.member == "serviceAccount:gateway@example-project.iam.gserviceaccount.com" &&
      google_project_iam_member.reference_reader.role == "roles/datastore.viewer" &&
      google_project_iam_member.reference_reader.condition[0].expression == "resource.name == 'projects/example-project/databases/mlc-reference'"
    )
    error_message = "Use a protected MongoDB-compatible database and grant the gateway read access only to that database."
  }
}
