# Production readiness checklist

[Back to the roadmap](README.md) · [v0.12.0 baseline](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.12.0)

**Proposed v1.0 scope** covers a single trusted workspace on Linux with Docker Compose and a MongoDB catalog, plus a Google Cloud deployment with a Firestore catalog. A catalog holds workspace configuration and grants. A report source is the database queried by a pipeline. Verify these separately. Keep Atlas, multi-instance operation and any other untested configuration outside the supported matrix until each has its own evidence.

Check a box when the linked PR, test run or release record shows the result. Record the version, environment, expected and actual outcome, and any exclusions. Use synthetic data and redact identifiers and credentials.

## v0.13 Install, upgrade and recovery

The [installer](../../deploy/selfhost/init.py) builds locally and [provisions sample data](../../deploy/selfhost/provision.js). The [Docker smoke](../../tests/smoke-local.sh) exercises the demo stack. The [self-hosting guide](../../deploy/selfhost/README.md#storage-and-recovery) describes backups, but a successful start alone cannot prove that a restored report works.

- [ ] **First PR · Install from the release.** Add a production mode that verifies the image checksum, starts the gateway and console from the same pinned image and skips sample users, sources and records. Keep the demo explicit. Test the actual installer in CI with a fresh state directory. Change the first password, add a separate read-only fixture, publish a dataset, restart and verify the same owner, grant and exact rows. A second run must preserve the handoff settings.
- [ ] **Recover a locked-out owner.** Today only a [Google operator](../administration.md#initialize-the-sandbox-owner) can reset the primary owner in the console. Provide a host-authorized recovery procedure for standalone installs after the bootstrap password file is gone. Require password replacement, invalidate prior sessions and verify that normal startup cannot reset the account. Keep secrets out of logs.
- [ ] **Upgrade and roll back.** Start with a populated v0.12.0 catalog. Check configuration and migration compatibility before writing. Simulate an interrupted upgrade, retry, then revert to the prior image or restore a compatible backup. Compare users, roles, connections, ordered pipelines, field grants and a saved report before and after. Keep revoked keys denied.
- [ ] **Restore on a new host.** Restore the MongoDB backup and the matching private state directory, including credentials, encryption key and initialization marker. Verify the [Compose project and volume](../../deploy/selfhost/init.py) match the restored state path. Confirm a mismatched key stops startup and the correct key allows a managed-source read. Invalidate restored sessions and reconcile access changes since the snapshot before reopening traffic. Record elapsed recovery time and data loss. Rehearse catalog key rotation.

## v0.14 Report continuity

[Republishing a dataset or rotating a source](../datasets.md#edit-republish-and-revoke) can invalidate grants. The [generic connector](../looker-studio.md#sandbox-sales-data-source) stores one reporting key per Google user, connector and gateway. Replacing it for one data source can affect others.

- [ ] **Show the impact before saving.** List affected datasets, joined collections, changed fields and stale reporting or MCP grants. Flag partial access and warn when a raw collection grant exposes fields excluded from a dataset. Show only dependencies the gateway knows about. Allow an operator to cancel without changing the revision.
- [ ] **Validate a report before publication.** Compare proposed fields and types with the current schema. Test the actual reporting path with a date range, a filter-only field, empty results, a type change after the preview window and [result overflow](../query.md#limits). Explain how to fix an incompatible result. Never present a truncated total as complete.
- [ ] **Rotate reporting keys.** [MCP keys](../mcp.md) already expire. Add expiry and advance warnings to [reporting tokens](../administration.md#issue-and-revoke-reporting-tokens) with a migration path for existing undated keys. Exercise two data sources sharing one key. Verify the replacement against both before revoking the old key. Require explicit approval of changed grants after a republish. Never carry new fields into an existing grant automatically.
- [ ] **Recheck live permissions.** Extend the [cache smoke](../../deploy/sandbox/dataset_smoke.py) and [join smoke](../../deploy/sandbox/joins_smoke.py) across both catalogs. Test joined-source removal, expiry and revocation independently. Warm the cache before each change and verify denial on the next gateway read. Check an unaffected grant still works. Record Looker Studio freshness separately from gateway caching.

## v0.15 Production operations

The [gateway Terraform stack](../../deploy/terraform/gateway/main.tf) reads sandbox state and defaults to demo sources. The gateway's [health endpoint](../../internal/gateway/server.go) reports process availability. [Request IDs and structured logs](../diagnostics.md) already support tracing individual failures.

- [ ] **Deploy independently.** Provide a Terraform production example with isolated state, explicit sources, identities, secret versions, resource limits and a private gateway. Plan in an empty project without sandbox outputs. Verify anonymous denial, deploy and roll back both services by digest and confirm zero drift. Rehearse restoring the Firestore catalog when a [pinned secret version](../../internal/control/secrets.go) has already been retired.
- [ ] **Protect administration.** Document and test an access policy for a public installation, including an identity proxy with MFA or equivalent protection for administrators. Verify that reporting and MCP clients still use their own scoped credentials and cannot enter the administration UI. Include a team offboarding drill covering sessions and separately issued keys.
- [ ] **Diagnose an outage.** Add bounded readiness checks, per-source connection tests, latency and error metrics, and alerts with recovery instructions. Simulate an unavailable catalog and one unavailable source separately. Confirm the latter leaves unrelated reports usable. Demonstrate alert delivery, request correlation and recovery.
- [ ] **Trace sensitive changes.** Provide an owner-only audit history with retention controls. Record opaque actor or key ID, action, resource revision, outcome, time and request ID. Trace a role change and credential rotation. Revoke a publishing key, confirm its earlier [MCP publication](../mcp.md) remains attributable and verify it cannot publish again. Deny viewers access to the history and exclude secrets, pipeline text and rows.

## v0.16 Provider and viewer tests

| Test surface | Existing evidence | Evidence still needed |
| --- | --- | --- |
| Native MongoDB | [Local query fixture](../../tests/smoke-local.sh) | Declare supported versions. Run the installed stack against an independent TLS source with a read-only identity. |
| Firestore Enterprise with MongoDB compatibility | [Sandbox reporting](../../deploy/sandbox/report_smoke.py) and [reference joins](../../deploy/sandbox/reference_smoke.py) | Repeat on an independent deployment. Document operator differences and missing Explain counters. |
| MongoDB Atlas | [Driver support only](../../README.md#how-a-query-reaches-your-data) | Use a dedicated test cluster and restricted network path. Verify SRV/TLS, permissions and credential rotation before advertising support. |
| Looker Studio | [Four tabs on one account](../sales-benchmark.md#concurrent-filter-changes) and [four API credentials](../sales-benchmark.md#reporting-api-latency) | Measure first load and concurrent filters under independent viewer identities. API times exclude browser rendering. |

- [ ] **Publish a compatibility matrix.** For each supported provider and version, verify discovery, field order and types, date and dimension filters, permitted and denied joins, Explain, query limits and exact results. Record unsupported operations explicitly.
- [ ] **Complete a first-time setup.** Guide a new operator through HTTPS configuration, connector packaging, Google authorization, scoped key entry and the [workspace handoff](../looker-studio.md#use-a-gateway-url-and-reporting-key). Add a setup check for mismatched origins, deployment IDs and missing grants. Open the saved pipeline without retyping it, build a chart, update the existing connector deployment and refresh the chart.
- [ ] **Test distinct viewers.** Use a private report copy with viewer credentials, four authorized Google accounts and separate reporting keys. Exercise regional filters concurrently. Time first load separately from subsequent interactions. Verify 10,000 orders and €1,524,015.36 overall, then [408 orders and €62,215.17](../looker-studio.md#sandbox-sales-data-source) for North, web, November 1–15. Restrict one viewer and verify a fresh gateway request denies the field while other viewers retain access.
- [ ] **Measure capacity.** Set a target workload and acceptable latency and error rates before the run. Record sample counts, median and p95 chart times, gateway cache hits and misses, timeouts, database connections and resource usage. Compare [managed and static connections](../../internal/gateway/access.go). In an isolated test deployment, exercise overload and recovery within a fixed cost budget. Publish the tested operating range and configuration.

## v1.0 Release decision

- [ ] A new operator follows only the published instructions to install, connect a source, publish a scoped report, upgrade, recover and roll back. Repeat for each supported deployment profile. Link the evidence above and list any remaining exclusions.
- [ ] Publish the API and catalog compatibility policy, supported upgrade paths, connector versions, release checksums, dependency inventory, vulnerability reporting process and operator guidance on backups, access and data retention.
- [ ] Follow the [release workflow](../../AGENTS.md#branches-and-commits). Run CI, dependency and image scans, authenticated sandbox checks and Terraform drift checks. Verify the release tree against staging and record the tested commit and deployed image digest. Hold the release for incorrect totals, unauthorized data access, unrecoverable state or a failed required check.
