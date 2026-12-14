# Operating the gateway

[Production Terraform](../deploy/terraform/production/README.md) · [Sandbox launcher](../deploy/sandbox/README.md) · [Audit history](audit.md) · [Private rehearsal](../deploy/terraform/rehearsal/README.md)

## Release compatibility

| Component | v1.0.0-rc.2 verification boundary |
| --- | --- |
| Standalone | Linux/amd64, Docker BuildKit and Compose. [Migrate from v0.16.1, v0.17.0 or v1.0.0-rc.1](../deploy/selfhost/README.md#upgrade-and-roll-back) with a paired cold backup. MongoDB 7.0.25 moves forward to the pinned 7.0.50 catalog. Keep the patched catalog on application rollback. Rollback to v0.17.0 or RC1 keeps the reporting listener. Older installers and backups require a separate rehearsal. |
| Google Cloud | Separate admin, reporting and gateway services with a Firestore catalog. Use the same image digest for all three services. Rehearse a compatible rollback without restoring old grants. The [production root](../deploy/terraform/production/README.md) needs its own live acceptance run. |
| HTTP clients and agents | Keep the v0.16.1 [v1 API](api.md) revision checks, scoped grants and expiration rules. Preserve unknown response fields when forwarding. Draft links are relative when no admin origin is configured. Clients should resolve them only on the private console. |
| Looker Studio | Retain the existing deployment IDs and credentials. The sandbox used generic version 5 and pinned version 8 with v0.16.1. No connector source changes in v0.17. Compare a fresh report request after each gateway upgrade. |
| Reporting sources | [Tested provider versions](roadmap/production.md#v016-provider-and-viewer-tests). The local metadata server is a separate dependency. Its patch version does not expand reporting source coverage. |

Use one trusted team per workspace. Apply the [maintenance policy](../SECURITY.md) and review the [changelog](../CHANGELOG.md) for each 0.x transition. Do not assume compatibility across minor releases. Upgrade the application with the matching checkout and preserve the original installation state. Keep backups private and test recovery before making changes.

## Access boundaries

| Caller | Endpoint | Required access |
| --- | --- | --- |
| Standalone team | Localhost or SSH tunnel on port 8093 | Host access and named workspace login |
| Production team | Admin origin | Organization account with MFA enforced by your identity provider, IAP membership and a named workspace login |
| Sandbox team | Local launcher with `--team` | Google Cloud portal invocation and discovery, then a named login |
| Sandbox operator | Local launcher | Explicit gateway, portal and proof-minting permissions |
| Looker Studio or API client | Reporting origin | Scoped reporting key |
| Agent | Reporting origin at `/mcp` | Enabled workspace, scoped MCP key and separate publishing permission where needed |
| Scheduler | Private gateway at `/ready` | Dedicated Cloud Run invoker identity |

Keep the underlying gateway IAM-private. The public transport returns 404 for the landing page, assets, session handlers and administration routes, including requests with a valid reporting or MCP key. The admin service does not serve reports or MCP. Never run the combined local transport as a public fallback. The production IAP boundary requires an organization sign-in test with an allowed and an excluded identity before onboarding. The personal sandbox exercises IAM and the loopback launcher separately.

### Offboard a teammate

1. Disable the workspace account in **Team members**. Verify that a previously open session cannot fetch **My account** or preview a query. Record the request ID for the successful `user.update` event.
2. Remove the user's IAP or portal membership, any operator privileges, inherited group access and service account impersonation rights. Reconcile Terraform and verify the denied login again. Limit operator use to maintenance. All operator sessions share the audit identity `operator`.
3. Review reporting and MCP credentials the person held. These have independent lifetimes. Revoke personal keys now. For a shared report, [rotate the key](administration.md#rotate-a-reporting-token), verify each consumer, then revoke the old key. Test a new request with the old credential and expect 401. Review the event history for previous publications and remaining grants.
4. Keep named users for routine work. If the person had privileged cloud or database access, review credential versions, sessions and deployment access with the project administrator.

## Firestore startup

Run `terraform init` with the updated provider lockfile before applying an admin-enabled Cloud Run stack. Terraform waits 210 seconds after first installing the catalog writer grant or replacing it. Existing installations also wait once on adoption. Later image-only deployments skip the wait. In a fresh sandbox, access still alternated between success and denial more than three minutes after provisioning began.

Before listening, the gateway reads catalog settings and the audit retention policy, then creates and removes a unique probe document in one Firestore transaction. This needs write access and leaves no probe or audit entry. The hosted admin and reporting proxies use their own service identity to check the private gateway's `/health` before listening. Neither probe redeems a ticket or runs a report.

A healthy cold start needs one successful probe. After any failed attempt the service requires seven consecutive successes spaced five seconds apart. Each attempt has a five-second timeout, with exponential backoff up to eight seconds for failures. The process exits if startup verification exceeds 210 seconds. This budget is separate from Terraform's one-time wait.

For repeated `startup pending` messages, inspect the logged status code and dependency. For `catalog`, check the selected database and the runtime identity's conditional writer grant. For `gateway`, check the proxy service account's invoker role and target URL. Verify the serving revision, `/ready`, a fresh login, an authenticated write, a scoped read and revocation before opening access. The service retries only the synthetic checks. Runtime readiness remains a read check and failed audit writes still block the operation.

## Monitor an installation

The [operations module](../deploy/terraform/modules/operations/main.tf) creates Cloud Logging metrics under the installation prefix. Chart `request_latency` as a percentile distribution in milliseconds, `server_errors` as a count and `ready` as a count of successful checks. Group by service and revision. A single failed request may appear at two layers. Use request IDs to correlate them. Metrics cover instrumented HTTP requests. Check Cloud Run request logs separately for ingress denials and startup failures.

A [scheduled OIDC request](https://docs.cloud.google.com/run/docs/triggering/using-scheduler) calls the private gateway every five minutes. It can incur cold starts and charges. **Operations** uses the owner-only readiness route. **Connections → Test connection** performs a separate read on one authorized collection per configured database. Test individual collections and chart results during publication as well.

| Signal | Trigger | First action and recovery check |
| --- | --- | --- |
| Catalog outage | `catalog_unavailable` | Check catalog name, IAM, region and database status. Compare `GET /health` (process) with `GET /ready` (two-second catalog check). Restore access and require readiness 200. |
| Source outage | `source_unavailable` | Use the test request ID. Check network, TLS, allowed collection and credential pin. Verify an unrelated report and repeat the five-second source test after repair. Source checks are on demand. |
| Incomplete audit | Gateway logs `audit_incomplete`, even on HTTP success | Match the request ID to [audit history](audit.md) and check the actual resource state. Reconcile aged pending entries, preserve the evidence and restore catalog writes. Never replay a mutation solely because its audit entry is pending. |
| Other failures | Other HTTP 5xx | Trace the request through the proxy and gateway. Check pending audit entries before retrying a change. |
| High latency | A request takes at least five seconds | Compare revisions and query plans. Check warm and cold latency and the number of documents examined. |
| Missing readiness | No successful sample for 15 minutes after the metric is active | Inspect the Scheduler execution, invoker and OIDC audience. Run an authenticated readiness check, then verify the next scheduled check. |

Log-match policies limit repeated notifications to one per policy per five minutes. A notification alone cannot prove recovery. Confirm status, compare a known report, and monitor subsequent scheduled executions. The [Pub/Sub delivery channel](https://docs.cloud.google.com/monitoring/support/notification-options) retains unacknowledged incident messages for seven days. Route it to a monitored consumer or configure existing verified production notification channels. Test human delivery before relying on paging.

Search Cloud Logging with a request ID copied from an error, test result or audit event. Restrict results to operational fields.

```bash
gcloud logging read "resource.type=\"cloud_run_revision\" AND jsonPayload.request_id=\"$REQUEST_ID\"" \
  --project="$PROJECT_ID" --freshness=1h --limit=10 \
  --format='table(timestamp,resource.labels.service_name,resource.labels.revision_name,jsonPayload.route,jsonPayload.status,jsonPayload.error_code,jsonPayload.duration_ms)'
```

## Recover a Firestore connection

1. Isolate the affected installation and pause changes. Record the last healthy revision, affected resource IDs and recovery time. Preserve current revocations, audit evidence and the current catalog before choosing a recovery point.
2. Restore to a separate, restricted catalog first. A catalog snapshot stores the numeric Secret Manager pin. It cannot restore a retired secret. Keep live clients and credential cleanup jobs away from the copy. Never attach a stale catalog with old accounts, sessions, grants or cleanup claims to live traffic.
3. For an isolated connection failure, recreate or edit the connection in the current catalog. Supply a fresh read-only URI through the protected console. Review the impact, keep the same collection restrictions and confirm a new revision. Never substitute a `latest` alias. For a full loss, rebuild in a clean workspace from reviewed configuration and dataset definitions, reauthorize users and issue new credentials. Preserve historical audit evidence separately.
4. Test the repaired connection and a second healthy source. Revalidate dependent datasets, review field scopes, reissue invalidated grants and compare exact report values. Verify that retired keys and sessions fail. Record elapsed time, the selected recovery point and any later changes requiring reconciliation.

The [rehearsal script](../deploy/sandbox/rehearsal.py) restores one synthetic connection document with a create-only precondition after disabling its dedicated secret version. It tests failure, isolation and replacement. A full Firestore disaster recovery exercise requires a separate restore and access review. For a standalone MongoDB catalog use the [paired backup procedure](../deploy/selfhost/README.md#storage-and-recovery).

## Roll back a deployment

Save the previous digest, configuration, compatible Terraform revision and source versions before changing traffic. Run a fresh plan for the prior compatible digest. Reject unexpected deletes, identity changes or unpinned versions. Apply the saved plan. Verify the serving digest, 100% traffic on each intended revision, anonymous denial, a protected login, readiness, scoped results, revocation and zero drift. Keep current authorization and audit state during an image rollback.

**The first split deployment has a compatibility boundary.** v0.14 cannot serve the public reporting-only command. Rehearse a downgrade using the [two private services](../deploy/terraform/rehearsal/README.md) and their dedicated state. If the first split release needs emergency recovery, keep the public transport on a working split build or take it offline. Roll back older combined services only behind IAM and verify them before deploying a corrected split build.

### Collect sandbox evidence

Follow the rehearsal guide to switch between the old and new digest, run `check` on each and restore the candidate. With the new image, save the output of `outage` while the test catalog is unavailable. Reapply the normal rehearsal configuration, then save the output of `recover`. Use a private working directory and check pipeline exit codes.

```bash
python3 -B deploy/sandbox/operations_smoke.py "$work/outage.log" "$work/recover.log"
```

The verifier matches failed and recovered request IDs with Cloud Logging, checks both incident policies in the sandbox subscription without acknowledging messages, and verifies scheduled readiness. Retain redacted evidence and tear down the disposable resources after inspecting the destruction plan.
