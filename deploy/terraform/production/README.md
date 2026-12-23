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

Use a fresh checkout for this environment. From the repository root, set the three values below, then edit the private variable file. Pick explicit collection lists and per-revision limits. Set `workspace_members` to the required Google users and groups. For initial setup or [owner recovery](#recover-the-primary-owner), set `bootstrap_operator` to the primary owner's Google identity, in the form `user:owner@example.org`. Sign that user into gcloud on the trusted bootstrap host.

The example mirrors the [sandbox gateway baseline](../../../docs/capacity.md) of one instance per revision, one vCPU, 512 MiB and four concurrent requests. Both proxies share these production limits and all three services can scale to zero. Budget database connections for overlapping revisions and brief excess instances under [Cloud Run scaling](https://docs.cloud.google.com/run/docs/configuring/max-instances). Measure latency, connection counts and permission changes on your actual installation before increasing capacity.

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

Include the owner's Google account in `workspace_members` directly or through an allowed group. The temporary `bootstrap_operator` grants do not add anyone to the IAP allowlist. Before creating the owner, check that this account can reach the workspace login through IAP with MFA enforced. Verify that a separate, excluded account cannot reach the login screen.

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

### Recover the primary owner

Use this procedure if the initial credential was lost, its 24-hour activation period expired, or the owner forgot their workspace password. It requires a working catalog and access to the original owner's Google identity. Recover that identity and IAP access with the identity administrator first if necessary. A reset invalidates existing workspace sessions for this owner. Separately issued reporting and MCP keys remain active.

1. Confirm the project, state bucket, original owner email and recovery authorization. Start with a clean plan. Set `bootstrap_operator` to the original owner. Review and apply a plan granting only the two temporary permissions described above. Keep the closing steps ready.
2. On the trusted host, run the following command using a new destination in a private directory. The explicit recovery flag reads the team inventory and resets only the active primary owner matching the operator email and account ID. The helper submits the observed revision once. Ordinary bootstrap never resets an existing account.

   ```bash
   set -o pipefail
   "$tf" -chdir="$prod" output -json owner_bootstrap |
     python3 -B "$prod/bootstrap.py" --recover-owner --password-file "$HOME/.mlc-recovery-password"
   ```

3. **Immediately remove `bootstrap_operator` even on failure.** Review and apply the [close plan](#create-the-first-owner). Check both grants were removed, the next plan has zero changes and the temporary operator no longer has direct gateway access. If interrupted after sending the reset, check the `user.reset_password` audit event before repeating. HTTP 409 during recovery indicates a concurrent change. Review the current state before a new attempt.
4. Sign in through IAP, replace the temporary password within 24 hours and remove the private password file. Sign in again and check the owner role, rejection of the old session and the [audit history](../../../docs/audit.md). For an interrupted initial setup with **no** primary owner, follow [first owner creation](#create-the-first-owner) instead. Stop on a mismatched account.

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

### Rehearse alerting and full catalog recovery

Use an isolated installation, a dedicated state bucket and synthetic data. Assign the responder and agree on a drill window before sending a test page. Record each transition in UTC. For an initial baseline, measure recovery and acknowledgement first. Before a formal acceptance run, agree on maximum time to acknowledge an alert, maximum downtime and maximum acceptable data loss. Record results in the [acceptance record](../../../docs/roadmap/acceptance.md#recovery-and-paging).

1. **Prepare the recovery material.** Protect the last working Terraform inputs, image digest, connector settings, source inventory, ordered dataset definitions, schemas, membership and grant reviews, and independent audit history. Record the recovery point. Make one later dataset change and revoke one test key. Preserve the revocation independently. Back up source databases and Google reports separately.
2. **Verify paging.** Coordinate a drill with the actual on-call recipient. Rehearse a source outage and a catalog outage separately on the isolated installation. Exercise the incomplete-audit policy with a labeled synthetic incident. Record detection, delivery, human acknowledgement and recovery for each policy. Confirm an unrelated report survives the source outage. Check the next scheduled readiness success. Investigate any missing or late page.
3. **Rebuild in isolation.** Start the recovery timer at loss of service. Suspend changes and isolate the old catalog. Preserve revocations and evidence. Use an isolated [Firestore recovery copy](https://docs.cloud.google.com/firestore/native/docs/pitr) if available to inspect configuration. Never attach a stale copy to live services. Rebuild a fresh workspace using the reviewed infrastructure and new numeric secret versions. Close owner bootstrap, test allowed and excluded IAP users, then reauthorize named users and recreate connections, datasets and reviewed grants. Keep MCP disabled until separately approved.
4. **Verify before cutover.** Reconnect a private test report to the replacement origin and connector deployment as needed. Check exact filtered and unfiltered totals against the synthetic source. Require old sessions, superseded credentials and the post-snapshot revoked key to fail. Check fresh authorized reads, denied fields, alert delivery, scheduled readiness and zero drift. Stop the timer when the refreshed chart is correct and access checks pass. Record elapsed time, the recovery point, changes lost or reconciled and whether both objectives held. Keep failed rehearsals out of service.

### Rollback

Keep the previous approved digest and compatible source versions. In an isolated three-service installation, record the reporting origin and serving revisions. Review a new plan changing only the version inputs, apply it, then repeat access, data, readiness, notification and drift checks. Verify the gateway, admin and reporting services each send 100% of traffic to the intended revision and the reporting URL stays unchanged. Roll forward and repeat. The services update separately. Watch for mixed revisions during the rollout and stop on unexpected permissions or incompatible catalog changes. Keep the current catalog and revocations during an image rollback.

**Use only approved releases supporting split administration and reporting.** The public proxy starts with `serve-reporting` so that older, combined-only images such as v0.14 refuse startup. Never remove this argument to force a downgrade. The [private rollback rehearsal](../rehearsal/README.md) intentionally uses a different, fully private topology.

## Offline verification

Run in a clean checkout before initializing a live backend. These tests exercise an empty state and mocked provider. They cannot verify organization policies, actual IAM propagation, Google sign-in or network reachability.

```bash
terraform -chdir=deploy/terraform/production init -backend=false -lockfile=readonly
terraform -chdir=deploy/terraform/production validate
terraform -chdir=deploy/terraform/production test -test-directory=plan-tests -no-color
python3 -B -m unittest discover -s deploy/terraform/production -p '*_test.py'
```
