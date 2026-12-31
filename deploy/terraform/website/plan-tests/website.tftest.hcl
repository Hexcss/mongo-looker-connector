mock_provider "google" {}

variables {
  project_id  = "example-publisher"
  region      = "europe-west1"
  hostname    = "mongo.example.org"
  dns_project = "example-dns"
  dns_zone    = "example-org"
  publisher   = "Example"
  support     = "support@example.org"
  image_uri   = "europe-west1-docker.pkg.dev/example-publisher/releases/website@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  # Ignore settings exported in an enrollment operator's shell.
  publish_dns  = false
  policy_date  = ""
  connector_id = ""
}

run "no_registration_permissions_or_dns_by_default" {
  command = plan
  assert {
    condition     = length(google_storage_bucket_iam_member.request) == 0 && length(google_storage_bucket_iam_member.status) == 0 && length(google_dns_record_set.site) == 0 && google_storage_bucket.registry.public_access_prevention == "enforced"
    error_message = "The preview must have no access to the private registry or create a DNS record."
  }
}

run "requests_only" {
  command = plan
  variables { policy_date = "2026-01-01" }
  assert {
    condition     = toset(google_project_iam_custom_role.request[0].permissions) == toset(["storage.objects.create"]) && toset(google_project_iam_custom_role.status[0].permissions) == toset(["storage.objects.get"]) && endswith(google_storage_bucket_iam_member.request[0].condition[0].expression, "/objects/requests/')")
    error_message = "The site may only submit requests and check individual statuses."
  }
}

run "no_deployment_in_preview" {
  command = plan
  variables { connector_id = "abcdefghijklmnopqrstuv" }
  expect_failures = [google_cloud_run_v2_service.site]
}

run "require_website_digest" {
  command = plan
  variables { image_uri = "example.org/gateway:latest" }
  expect_failures = [var.image_uri]
}
