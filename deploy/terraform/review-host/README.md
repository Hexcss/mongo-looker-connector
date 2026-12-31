# Sandbox reporting hostname

This root adds an HTTPS alias to the existing public sandbox reporting proxy. It checks the proxy's serving mode before mapping it. The original Cloud Run URL, IAM permissions, workspace handoff and private admin service stay unchanged. Existing reporting keys still work on the alias. Use short-lived, dataset-only keys for synthetic review data.

The publishing site, review hostname and gateway each have separate Terraform state. [Cloud Run direct mappings](https://cloud.google.com/run/docs/mapping-custom-domains) are a preview feature. Choose a production HTTPS frontend before the gallery submission.

## Create a mapping

Start from an existing [sandbox](../README.md) with the reporting proxy enabled. Verify domain ownership and inspect the public zone for conflicting records, including wildcards. Choose a dedicated hostname under your control. Keep the website and administration on different hosts.

```sh
export PROJECT_ID=example-sandbox OPERATOR_ACCOUNT=operator@example.org
export TF_VAR_region=europe-west1 TF_VAR_reporting_hostname=reports.example.org
export TF_VAR_dns_project=example-dns TF_VAR_dns_zone=example-org
tf=deploy/terraform/with-account
review=deploy/terraform/review-host
umask 077
work=$(mktemp -d)
"$tf" -chdir="$review" init -lockfile=readonly -backend-config="bucket=$PROJECT_ID-tfstate"
"$tf" -chdir="$review" plan -out="$work/mapping.tfplan"
```

Expect one new mapping to `mlc-console` in reporting mode. Apply the saved plan after reviewing it.

```sh
"$tf" -chdir="$review" apply "$work/mapping.tfplan"
"$tf" -chdir="$review" output -json mapping
```

## Publish the CNAME and proof

Confirm a single CNAME to Google's hosted service. Generate the proof for this exact HTTPS origin on the [registration page](https://mongo.hexcss.com/register). Save the request reference privately. Only the public TXT value belongs in `TF_VAR_proof`. Keep the same DNS variables on subsequent plans to avoid removing either record.

```sh
export TF_VAR_publish_reporting_dns=true TF_VAR_proof="$PUBLIC_TXT_VALUE"
"$tf" -chdir="$review" plan -out="$work/records.tfplan"
```

Confirm that the only additions are the hostname CNAME and a TXT record at `_mlc.<hostname>`. Apply the reviewed plan and check for drift.

```sh
"$tf" -chdir="$review" apply "$work/records.tfplan"
"$tf" -chdir="$review" plan -detailed-exitcode
dig +short "$TF_VAR_reporting_hostname" CNAME
dig +short "_mlc.$TF_VAR_reporting_hostname" TXT
```

Submit the request on the registration page. It should show **pending**. Wait for TLS to work without certificate exceptions. Confirm `GET /api/v1/connections` returns 401 without a key, and `GET /api/v1/admin/me` and `POST /session/login` return 404. Compare the synthetic [sales totals](../../../docs/sales-benchmark.md) through the new and original origins. Revoke the temporary key, check denial, then follow the [publisher review](../../../docs/connector-review.md#publisher-commands).

Before retiring the hostname, [withdraw the gateway](../../../docs/connector-review.md#withdraw-a-gateway) and retire affected deployments. Remove the proof and CNAME before removing the mapping.
