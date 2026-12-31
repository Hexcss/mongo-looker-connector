# Publisher website

This independent root deploys the [public site](../../../cmd/website), a dedicated Cloud Run identity, a private registration bucket and a custom hostname. It does not import gateway or production state. Use a separate state bucket per environment, including separate preview and production deployments. The website never needs a database connection, reporting token, gateway invoker grant or permission to manage Apps Script.

## Preview

Use the repository's Go toolchain and Node 22. For a local preview run `go run ./cmd/website` and open [127.0.0.1:8094](http://127.0.0.1:8094). Without a site origin the server binds only to loopback. Keep the registry directory outside the web root and repository. For the browser suite, run `npm ci` in `frontend`, install Playwright Chromium there, then from the repository root run

```sh
go build -o /tmp/mlc-website ./cmd/website
node frontend/tests/website.mjs /tmp/mlc-website
```

Use a billing-enabled project with Artifact Registry, Cloud Run, Cloud Storage and IAM enabled. The DNS project needs Cloud DNS. The deployer needs a verified domain and permission to add the new record in the authoritative public zone. Review existing records for conflicts first. The example uses [Cloud Run's direct mapping](https://cloud.google.com/run/docs/mapping-custom-domains), which Google classifies as preview. Use a supported region for testing. Choose a production HTTPS frontend and verify it before submitting a production site.

Build the site image from the repository root with `docker build --platform linux/amd64 --provenance=false -f cmd/website/Dockerfile -t "$REGISTRY/website:$REVISION" .`. Scan the resulting image and publish it to the authorized registry. Check the registry digest against the scanned image configuration. Supply these environment variables privately. The display name and support email are rendered publicly.

```sh
export PROJECT_ID=example-publisher OPERATOR_ACCOUNT=operator@example.org
export TF_VAR_region=europe-west1 TF_VAR_hostname=mongo.example.org
export TF_VAR_dns_project=example-dns TF_VAR_dns_zone=example-org
export TF_VAR_publisher='Example Publisher' TF_VAR_support=support@example.org
export TF_VAR_image_uri="$REGISTRY/website@$DIGEST"
tf=deploy/terraform/with-account
site=deploy/terraform/website
umask 077
work=$(mktemp -d)
"$tf" -chdir="$site" init -lockfile=readonly -backend-config="bucket=$PROJECT_ID-tfstate"
"$tf" -chdir="$site" plan -out="$work/site.tfplan"
```

Review the plan. Expect only a site, a new dedicated identity, a private bucket and a domain mapping. Apply that exact plan, check the single mapping target and verify there is no conflicting DNS entry.

```sh
"$tf" -chdir="$site" apply "$work/site.tfplan"
"$tf" -chdir="$site" output -json mapping
export TF_VAR_publish_dns=true
"$tf" -chdir="$site" plan -out="$work/dns.tfplan"
```

After reviewing the new CNAME, apply only the saved plan. Keep `TF_VAR_publish_dns=true` on future plans or Terraform will propose record removal. Wait for TLS and verify the site.

```sh
"$tf" -chdir="$site" apply "$work/dns.tfplan"
"$tf" -chdir="$site" plan -detailed-exitcode
python3 -B connector/review.py --site-origin "https://$TF_VAR_hostname" --preview
```

## Enabling registration

By default the public website is marked noindex, displays draft policy notices and **cannot read or write the registry**. It generates sample proof instructions. Once the publisher has reviewed the exact privacy, retention and terms text and approved enrollment, set `TF_VAR_policy_date` to the approved, effective date in YYYY-MM-DD format and review a new plan. This opens registration and grants the site only object creation under `requests/` and single-object reads for status. It cannot list, delete, overwrite or approve registrations. Check the bucket's public access prevention and the conditional IAM binding. Test the production configuration in isolation with a controlled hostname first.

For the existing publisher site keep `TF_VAR_policy_date=2026-12-31` and `TF_VAR_publish_dns=true`. If Cloud Storage cannot find a newly created custom role during initial activation, verify both roles exist in the bucket project, allow time for propagation and generate a fresh plan. Review the remaining changes before applying. Verify a new request can read its status, then check for drift.

Only set `TF_VAR_connector_id` after a separate public deployment is ready for users. Keep the hostname, publisher, policy date, address and DNS setting explicit on every plan. To close intake, clear the connector ID and policy date and apply a reviewed plan. That action does not revoke already deployed gateways. Follow the [withdrawal procedure](../../../docs/connector-review.md#withdraw-a-gateway) separately.

The operator reviewing requests needs list and get access in this dedicated bucket and create access under `approved/` and `revoked/`. Keep object deletion with the designated retention administrator. Restrict access to plans and state. Maintain access review, support, retention and removal procedures outside Terraform. The bucket will not force-delete records.

## Test

```sh
terraform -chdir=deploy/terraform/website test -test-directory=plan-tests
go test -race ./cmd/website ./internal/registry
python3 -B connector/gallery_test.py
python3 -B connector/review_test.py
```
