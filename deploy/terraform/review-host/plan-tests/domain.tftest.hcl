mock_provider "google" {
  mock_data "google_cloud_run_v2_service" {
    defaults = {
      invoker_iam_disabled = true
      template = [{ containers = [{
        args = ["serve-reporting"]
        env  = [{ name = "MLC_HOSTED_MODE", value = "reporting" }]
      }] }]
    }
  }
}

variables {
  project_id            = "example-sandbox"
  region                = "europe-west1"
  dns_project           = "example-dns"
  dns_zone              = "example-org"
  reporting_hostname    = "reports.example.org"
  publish_reporting_dns = false
  proof                 = ""
}

run "mapping_first" {
  command = plan
  assert {
    condition     = google_cloud_run_domain_mapping.reporting.spec[0].route_name == "mlc-console" && length(google_dns_record_set.reporting) == 0 && length(google_dns_record_set.proof) == 0
    error_message = "Review the mapping before publishing DNS."
  }
}

run "publish_verified_host" {
  command = plan
  variables {
    publish_reporting_dns = true
    proof                 = "mlc-reporting-v1=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  }
  assert {
    condition = (
      google_dns_record_set.reporting[0].type == "CNAME" &&
      google_dns_record_set.reporting[0].project == "example-dns" &&
      google_dns_record_set.reporting[0].name == "reports.example.org." &&
      google_dns_record_set.proof[0].type == "TXT" &&
      google_dns_record_set.proof[0].name == "_mlc.reports.example.org." &&
      one(google_dns_record_set.proof[0].rrdatas) == "\"${var.proof}\""
    )
    error_message = "Use the reviewed reporting subdomain and its public TXT proof."
  }
}

run "reject_private_reference" {
  command = plan
  variables {
    publish_reporting_dns = true
    proof                 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  }
  expect_failures = [var.proof]
}

run "reject_missing_cname" {
  command = plan
  variables {
    proof = "mlc-reporting-v1=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  }
  expect_failures = [google_dns_record_set.proof]
}

run "reject_path" {
  command = plan
  variables {
    reporting_hostname = "reports.example.org/admin"
  }
  expect_failures = [var.reporting_hostname]
}

run "reject_admin" {
  command = plan
  override_data {
    target = data.google_cloud_run_v2_service.reporting
    values = {
      invoker_iam_disabled = true
      template = [{ containers = [{
        args = ["serve-console"]
        env  = [{ name = "MLC_HOSTED_MODE", value = "admin" }]
      }] }]
    }
  }
  expect_failures = [google_cloud_run_domain_mapping.reporting]
}
