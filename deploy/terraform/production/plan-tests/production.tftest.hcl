mock_provider "google" {}
mock_provider "time" {}

override_data {
  target = data.google_project.current
  values = { number = "123456789012" }
}

variables {
  project_id        = "example-production"
  region            = "europe-west1"
  image_uri         = "europe-west1-docker.pkg.dev/example-production/releases/gateway@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  workspace_members = ["group:analytics@example.org"]
  connections = {
    sales = {
      secret_id = "sales-reader"
      version   = "13"
      databases = { revenue = ["orders", "zones"] }
    }
  }
  limits = { max_instances = 1, concurrency = 4, memory_mib = 512 }
}

run "no_implicit_sources" {
  command = plan
  variables { connections = {} }
  expect_failures = [var.connections]
}

run "no_unrestricted_sources" {
  command = plan
  variables {
    connections = {
      sales = { secret_id = "sales-reader", version = "2", databases = { sales = [] } }
    }
  }
  expect_failures = [var.connections]
}

run "no_mutable_secrets" {
  command = plan
  variables {
    connections = {
      sales = { secret_id = "sales-reader", version = "latest", databases = { sales = ["orders"] } }
    }
  }
  expect_failures = [var.connections]
}

run "no_mutable_images" {
  command = plan
  variables { image_uri = "europe-west1-docker.pkg.dev/example-production/releases/gateway:latest" }
  expect_failures = [var.image_uri]
}

run "no_foreign_release_registry" {
  command = plan
  variables { image_uri = "europe-west1-docker.pkg.dev/different-project/releases/gateway@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" }
  expect_failures = [google_cloud_run_v2_service.gateway]
}

run "isolate_managed_credentials" {
  command = plan
  variables {
    connections = {
      sales = { secret_id = "mlc-prod-managed-connections", version = "2", databases = { sales = ["orders"] } }
    }
  }
  expect_failures = [google_cloud_run_v2_service.gateway]
}

run "reject_public_workspace" {
  command = plan
  variables { workspace_members = ["allAuthenticatedUsers"] }
  expect_failures = [var.workspace_members]
}

run "reject_group_bootstrap" {
  command = plan
  variables { bootstrap_operator = "group:staff@example.org" }
  expect_failures = [var.bootstrap_operator]
}

run "enforce_resource_limits" {
  command = plan
  variables { limits = { max_instances = 0, concurrency = 0, memory_mib = 1 } }
  expect_failures = [var.limits]
}

run "independent_production" {
  command = plan
  variables { connector_id = "prod-connector" }

  assert {
    condition = (
      google_cloud_run_v2_service.gateway.invoker_iam_disabled == false &&
      google_cloud_run_v2_service.proxy["admin"].invoker_iam_disabled == false &&
      google_cloud_run_v2_service.proxy["admin"].iap_enabled &&
      google_cloud_run_v2_service_iam_binding.iap.members == toset(["serviceAccount:service-123456789012@gcp-sa-iap.iam.gserviceaccount.com"]) &&
      google_iap_web_cloud_run_service_iam_binding.workspace.members == var.workspace_members &&
      length(google_service_account_iam_member.bootstrap) == 0 &&
      length(google_cloud_run_v2_service_iam_member.bootstrap) == 0 &&
      length(google_cloud_run_v2_service_iam_member.transport) == 2 &&
      google_cloud_run_v2_service.proxy["reporting"].invoker_iam_disabled &&
      one(google_cloud_run_v2_service.proxy["reporting"].template[0].containers[0].args) == "serve-reporting" &&
      one([for e in google_cloud_run_v2_service.proxy["reporting"].template[0].containers[0].env : e.value if e.name == "MLC_HOSTED_MODE"]) == "reporting" &&
      one([for e in google_cloud_run_v2_service.proxy["admin"].template[0].containers[0].env : e.value if e.name == "MLC_HOSTED_MODE"]) == "admin"
    )
    error_message = "Only reporting may be public. The admin portal needs IAP and a closed bootstrap path."
  }

  assert {
    condition = alltrue([for service in [google_cloud_run_v2_service.gateway, google_cloud_run_v2_service.proxy["admin"], google_cloud_run_v2_service.proxy["reporting"]] :
      service.template[0].containers[0].image == var.image_uri &&
      service.template[0].containers[0].resources[0].limits["memory"] == "512Mi" &&
      service.template[0].max_instance_request_concurrency == 4 &&
      service.template[0].scaling[0].max_instance_count == 1
    ])
    error_message = "Run all components from the same immutable image under explicit resource limits."
  }

  assert {
    condition = (
      length(google_secret_manager_secret_iam_member.reader) == 1 &&
      google_secret_manager_secret_iam_member.reader["sales-reader"].role == "roles/secretmanager.secretAccessor" &&
      one([for e in google_cloud_run_v2_service.gateway.template[0].containers[0].env : e.value_source[0].secret_key_ref[0].version if e.name == "MONGODB_URI_1"]) == "13" &&
      one([for e in google_cloud_run_v2_service.gateway.template[0].containers[0].env : e.value if e.name == "GATEWAY_CONNECTIONS"]) == jsonencode([
        { id = "sales", uriEnv = "MONGODB_URI_1", databases = { revenue = ["orders", "zones"] } }
      ]) &&
      google_firestore_database.catalog.delete_protection_state == "DELETE_PROTECTION_ENABLED" &&
      time_sleep.catalog_grant.create_duration == "210s" &&
      google_firestore_database.catalog.point_in_time_recovery_enablement == "POINT_IN_TIME_RECOVERY_ENABLED" &&
      google_firestore_field.ttl["auditEvents"].field == "expiresAt"
    )
    error_message = "Pin explicit source URIs, protect the production catalog, and retire expired audit history."
  }

  assert {
    condition = (
      output.reporting_origin == "https://mlc-prod-reporting-123456789012.europe-west1.run.app" &&
      output.admin_origin == "https://mlc-prod-admin-123456789012.europe-west1.run.app" &&
      output.alert_subscription == "mlc-prod-incidents" &&
      one([for e in google_cloud_run_v2_service.gateway.template[0].containers[0].env : e.value if e.name == "MLC_MCP_ORIGIN"]) == output.reporting_origin &&
      one([for e in google_cloud_run_v2_service.gateway.template[0].containers[0].env : e.value if e.name == "MLC_ADMIN_ORIGIN"]) == output.admin_origin &&
      one([for e in google_cloud_run_v2_service.gateway.template[0].containers[0].env : e.value if e.name == "MLC_LOOKER_GATEWAY_ORIGIN"]) == output.reporting_origin
    )
    error_message = "Generate independent reporting and workspace origins and direct Looker to the public scoped endpoint."
  }
}

run "temporary_bootstrap" {
  command = plan
  variables { bootstrap_operator = "user:owner@example.org" }
  assert {
    condition = (
      google_service_account_iam_member.bootstrap[0].member == var.bootstrap_operator &&
      output.owner_bootstrap.operator == "owner@example.org" &&
      output.owner_bootstrap.gateway == "https://mlc-prod-gateway-123456789012.europe-west1.run.app" &&
      google_service_account_iam_member.bootstrap[0].role == "roles/iam.serviceAccountOpenIdTokenCreator" &&
      google_cloud_run_v2_service_iam_member.bootstrap[0].member == var.bootstrap_operator &&
      google_cloud_run_v2_service_iam_member.bootstrap[0].role == "roles/run.invoker"
    )
    error_message = "Only the explicit operator may mint a deployment-specific owner proof while bootstrap is open."
  }
}
