mock_provider "google" {}

override_data {
  target = data.terraform_remote_state.sandbox
  values = {
    outputs = {
      database    = "mlc-sandbox"
      mongodb_uri = "mongodb://fixture.example/mlc-sandbox"
      registry    = "europe-west1-docker.pkg.dev/example-project/mlc-sandbox"
    }
  }
}

variables {
  project_id    = "example-project"
  image_uri     = "europe-west1-docker.pkg.dev/example-project/mlc-sandbox/gateway@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  admin_members = ["user:owner@example.org"]
}

run "no_public_access" {
  command = plan
  variables { admin_members = ["allUsers"] }
  expect_failures = [var.admin_members]
}

run "reject_outside_images" {
  command = plan
  variables { image_uri = "europe-west1-docker.pkg.dev/other-project/other/gateway@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" }
  expect_failures = [google_cloud_run_v2_service.gateway]
}

run "private_disposable_pair" {
  command = plan
  assert {
    condition = (
      google_cloud_run_v2_service.gateway.name == "mlc-rehearsal-gateway" &&
      google_cloud_run_v2_service.hosted.name == "mlc-rehearsal-console" &&
      !google_cloud_run_v2_service.gateway.invoker_iam_disabled &&
      !google_cloud_run_v2_service.hosted.invoker_iam_disabled &&
      !google_cloud_run_v2_service.gateway.deletion_protection &&
      !google_cloud_run_v2_service.hosted.deletion_protection &&
      google_cloud_run_v2_service.gateway.template[0].containers[0].image == var.image_uri &&
      google_cloud_run_v2_service.hosted.template[0].containers[0].image == var.image_uri &&
      google_cloud_run_v2_service_iam_binding.console.members == var.admin_members &&
      google_service_account_iam_binding.proof.members == var.admin_members
    )
    error_message = "Use private, disposable services running the same digest with dedicated operator access."
  }
  assert {
    condition = (
      google_firestore_database.catalog.name == "mlc-rehearsal" &&
      google_firestore_database.catalog.deletion_policy == "DELETE" &&
      google_secret_manager_secret.managed.secret_id == "mlc-rehearsal-secrets" &&
      !google_secret_manager_secret.managed.deletion_protection &&
      google_project_iam_member.fixture.role == "roles/datastore.viewer" &&
      local.gateway_env.MLC_ADMIN_DATABASE == google_firestore_database.catalog.name &&
      !contains(keys(local.gateway_env), "MLC_REHEARSAL_CATALOG_OUTAGE") &&
      local.gateway_env.MLC_HOSTED_LOGIN_ENABLED == "true" &&
      output.admin_audience == "https://mlc-admin.invalid/projects/example-project/locations/europe-west1/services/mlc-rehearsal-gateway"
    )
    error_message = "The rehearsal must use a separate catalog, managed secret and operator assertion."
  }
}

run "catalog_outage" {
  command = plan
  variables { catalog_unavailable = true }
  assert {
    condition = (
      local.gateway_env.MLC_ADMIN_DATABASE == "mlc-rehearsal-unavailable" &&
      lookup(local.gateway_env, "MLC_REHEARSAL_CATALOG_OUTAGE", "false") == "true" &&
      google_firestore_database.catalog.name == "mlc-rehearsal" &&
      local.gateway_env.MONGODB_URI == "mongodb://fixture.example/mlc-sandbox"
    )
    error_message = "Inject a catalog outage by redirecting only the rehearsal gateway."
  }
}
