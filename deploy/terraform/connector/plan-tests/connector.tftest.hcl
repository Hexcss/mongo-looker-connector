mock_provider "google" {}

variables {
  project_id           = "example-publisher"
  connector_project_id = "example-connector"
}

run "dedicated_standard_project" {
  command = plan
  assert {
    condition = (
      google_project.connector.deletion_policy == "PREVENT" &&
      google_project.connector.name == "MongoDB Reporting" &&
      google_project_service.script.project == var.connector_project_id &&
      google_project_service.script.service == "script.googleapis.com" &&
      !google_project_service.script.disable_on_destroy
    )
    error_message = "Protect the consent project and enable the Apps Script API on that project alone."
  }
}

run "reject_publisher_project" {
  command = plan
  variables { connector_project_id = "example-publisher" }
  expect_failures = [google_project.connector]
}

run "reject_project_number" {
  command = plan
  variables { connector_project_id = "123456789" }
  expect_failures = [var.connector_project_id]
}
