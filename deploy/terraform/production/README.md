# Production on Google Cloud

This Terraform root deploys one workspace in a dedicated project. It needs no fixture data, existing connector installation or remote infrastructure outputs. Its GCS state lives under `production/services`. Use a separate bucket for every installation, including an evaluation installation.

| Endpoint | Who can use it | Purpose |
| --- | --- | --- |
| `admin_origin` | Google users or groups allowed through Identity-Aware Proxy (IAP), then named workspace accounts | Administration, authoring and the audit history |
| `reporting_origin` | Clients with a reporting key or a separately scoped MCP key | Looker Studio requests and `/mcp` |
| `gateway_url` | The two proxy identities, a scheduler probe identity and a temporary bootstrap operator when enabled | Private gateway with Cloud Run invoker IAM and application authorization |

The proxies run separate modes of the same image. Only the gateway identity has permission to use the [named Firestore catalog](https://docs.cloud.google.com/firestore/native/docs/manage-databases#database_with_iam_conditions) and read the declared source secrets. Managed connections have a dedicated Secret Manager container. Its custom role grants version access, creation, listing and destruction only on that secret. The catalog has point-in-time recovery, delete protection and TTL policies for expired sessions, drafts and audit records.

## Prerequisites

1. Choose a billing-enabled project, a region supported by Cloud Run, Firestore and Cloud Scheduler, and a private, versioned GCS state bucket with public access prevention. The [state bucket bootstrap](../README.md#state-bucket) can prepare a new bucket in a clean checkout. Use separate deployment credentials from your other environments. Restrict access to state, saved plans and local variable files.
2. Use Terraform 1.7 or later, Python 3.11 or later and gcloud. The deployer needs state access, Service Usage and Resource Manager access, authority to manage the listed services, IAM bindings and custom role, and permission to attach the new service identities. Review inherited invoker, IAP, secret access and service account impersonation grants before deployment. An inherited direct gateway grant can circumvent the intended IAP boundary.
3. Enforce MFA for all allowed Google identities at the identity provider, including the bootstrap operator. This root configures [IAP on the admin service](https://docs.cloud.google.com/run/docs/securing/identity-aware-proxy-cloud-run) and a service-specific allowlist. It does not configure or verify your organization's MFA policy. Use members of the same organization with the Google-managed OAuth client. For external users or a standalone project, complete Google's custom OAuth client setup before granting access. The reporting service requires organization policy to permit public Cloud Run ingress. Keep the default [Cloud Run service URLs](https://docs.cloud.google.com/run/docs/triggering/https-request#deterministic) enabled.
4. Stage an approved `linux/amd64` image in the target project's regional Artifact Registry. Use the complete `@sha256` URI. Provision an existing Secret Manager secret with an enabled numeric version for each static source. Supply the TLS MongoDB URI directly to Secret Manager using a secure channel. Keep URI contents, keys and passwords out of Terraform. Grant the source identity read-only access to the intended collections. This root uses default Cloud Run networking. Confirm reachability without opening the database to arbitrary addresses.

## Prepare and deploy

Use a fresh checkout for this environment. From the repository root, set the three values below, then edit the private variable file. Pick explicit collection lists and per-revision limits. All three services use one vCPU per instance, scale to zero and share the same configured limits. Set `workspace_members` to the required Google users and groups. For the first deployment only, set `bootstrap_operator` to one of those users, in the form `user:owner@example.org`. Sign that user into gcloud on the trusted bootstrap host.

```bash
export PROJECT_ID='your-production-project'
export OPERATOR_ACCOUNT='your-deployer@example.org'
export STATE_BUCKET='your-production-state-bucket'
tf=deploy/terraform/with-account
prod=deploy/terraform/production
umask 077
cp -n "$prod/production.tfvars.example" "$prod/production.tfvars"
```

The wrapper uses the explicit gcloud account for both provider and backend and sets the project ID. The example uses fictional resources. Check the target bucket, project, secret IDs, principal list, image, alert destinations and costs before applying. Enable a verified on-call destination through `notification_channels` or connect an incident consumer to the generated subscription before admitting users.

```bash
"$tf" -chdir="$prod" init -lockfile=readonly -backend-config="bucket=$STATE_BUCKET"
"$tf" -chdir="$prod" validate
"$tf" -chdir="$prod" plan -var-file=production.tfvars -out=release.tfplan
"$tf" -chdir="$prod" show release.tfplan
"$tf" -chdir="$prod" apply release.tfplan
```

### Create the first owner

Enabling bootstrap temporarily grants the specified operator direct gateway invocation and permission to mint the separate operator assertion. **This is full operator access.** Keep the window short. Pipe the trusted Terraform output to the bootstrap helper on a private host, without recording the output. The helper uses the selected bootstrap user's gcloud account and creates a new file with mode 0600. It refuses to overwrite an existing file. HTTP 409 means the owner already exists.

```bash
set -o pipefail
"$tf" -chdir="$prod" output -json owner_bootstrap |
  python3 -B "$prod/bootstrap.py" --password-file "$HOME/.mlc-initial-password"
```

Remove `bootstrap_operator` from the variable file immediately, including after any interrupted setup. Review and apply a fresh plan to close both grants.

```bash
"$tf" -chdir="$prod" plan -var-file=production.tfvars -out=close.tfplan
"$tf" -chdir="$prod" apply close.tfplan
"$tf" -chdir="$prod" output -raw admin_origin
```

Visit the admin origin, complete IAP sign-in and use the bootstrap email and temporary password to set a new password. Remove the temporary file once the password change succeeds. Grant each teammate a distinct workspace role. IAP checks access to the service, while the named session determines the workspace role and recorded actor. Offboard a user by disabling the workspace account, removing IAP access including group membership, and separately revoking any reporting or MCP keys they held. Check that the existing session and each revoked key are denied.

## Verify and operate

Run these anonymous probes without following redirects or passing credentials.

```bash
gateway=$("$tf" -chdir="$prod" output -raw gateway_url)
admin=$("$tf" -chdir="$prod" output -raw admin_origin)
reports=$("$tf" -chdir="$prod" output -raw reporting_origin)
curl -sS -o /dev/null -w '%{http_code}\n' "$gateway/ready"
curl -sS -o /dev/null -w '%{http_code}\n' "$admin/"
curl -sS -o /dev/null -w '%{http_code}\n' "$reports/admin/"
curl -sS -o /dev/null -w '%{http_code}\n' "$reports/api/v1/connections"
"$tf" -chdir="$prod" plan -var-file=production.tfvars -detailed-exitcode
```

Expect a gateway denial, an IAP redirect or denial, HTTP 404 for the public admin path, HTTP 401 for discovery without a key and exit code 0 for Terraform. A plan exit code of 2 indicates changes. Test an authorized and an excluded Google identity in separate browser profiles. In the workspace, test each source, query a known dataset, check the exact results, and exercise an out-of-scope field. Verify a reporting key cannot open the console. Register the reporting origin with the [generic connector](../../../docs/looker-studio.md), then set `connector_id` and reapply to enable Looker handoff. MCP remains separately controlled in the workspace.

Cloud Scheduler calls the private readiness endpoint every five minutes. Confirm successful runs and verify a notification reaches the on-call team. The `alert_subscription` output identifies the Pub/Sub incident queue. A queue alone does not page a person. See the [operations guide](../../../docs/operations.md) for request correlation, catalog failures, isolated source failures, latency and error alerts. Before a release, rehearse recovery with disposable resources, including a restored connection whose credential version has retired. Catalog recovery cannot recover a destroyed secret version.

### Rollback

Keep the previous approved digest and compatible source versions. Review a new plan changing only the version inputs, apply it, then repeat access, data, readiness, notification and drift checks. The services update separately. Watch for mixed revisions during the rollout and stop on unexpected permissions or incompatible catalog changes. Keep the current catalog and revocations during an image rollback.

**Use only approved releases supporting split administration and reporting.** The public proxy starts with `serve-reporting` so that older, combined-only images such as v0.14 refuse startup. Never remove this argument to force a downgrade. The [private rollback rehearsal](../rehearsal/README.md) intentionally uses a different, fully private topology.

## Offline verification

Run in a clean checkout before initializing a live backend. These tests exercise an empty state and mocked provider. They cannot verify organization policies, actual IAM propagation, Google sign-in or network reachability.

```bash
terraform -chdir=deploy/terraform/production init -backend=false -lockfile=readonly
terraform -chdir=deploy/terraform/production validate
terraform -chdir=deploy/terraform/production test -test-directory=plan-tests -no-color
python3 -B -m unittest discover -s deploy/terraform/production -p '*_test.py'
```
