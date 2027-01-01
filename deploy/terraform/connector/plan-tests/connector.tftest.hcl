mock_provider "google" {}

variables {
  project_id           = "example-publisher"
  connector_project_id = "example-connector"
}

run "dedicated_standard_project" {
  command = plan
  variables { project_iam_admins = {} }
  assert {
    condition = (
      length(google_project_iam_member.admin) == 0 &&
      google_project.connector.deletion_policy == "PREVENT" &&
      google_project.connector.name == "MongoDB Reporting" &&
      google_project_service.script.project == var.connector_project_id &&
      google_project_service.script.service == "script.googleapis.com" &&
      !google_project_service.script.disable_on_destroy
    )
    error_message = "Protect the consent project and enable the Apps Script API on that project alone."
  }
}

run "project_access_only" {
  command = plan
  variables { project_iam_admins = { backup = "backup@example.org" } }
  assert {
    condition = (
      length(google_project_iam_member.admin) == 1 &&
      google_project_iam_member.admin["backup"].project == var.connector_project_id &&
      google_project_iam_member.admin["backup"].member == "user:backup@example.org" &&
      google_project_iam_member.admin["backup"].role == "roles/resourcemanager.projectIamAdmin"
    )
    error_message = "Grant the named user Project IAM Admin only on the dedicated connector project."
  }
}

run "reject_special_principals" {
  command = plan
  variables { project_iam_admins = { backup = "allUsers" } }
  expect_failures = [var.project_iam_admins]
}

run "reject_iam_prefix" {
  command = plan
  variables { project_iam_admins = { backup = "group:team@example.org" } }
  expect_failures = [var.project_iam_admins]
}

run "keep_addresses_out_of_resource_names" {
  command = plan
  variables { project_iam_admins = { "backup@example.org" = "backup@example.org" } }
  expect_failures = [var.project_iam_admins]
}

run "reject_duplicate_grants" {
  command = plan
  variables { project_iam_admins = { first = "admin@example.org", second = "ADMIN@example.org" } }
  expect_failures = [var.project_iam_admins]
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
