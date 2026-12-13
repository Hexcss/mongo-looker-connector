# Production readiness checklist

[Back to the roadmap](README.md) · [v0.13.0 baseline](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.13.0)

**Proposed v1.0 scope** covers a single trusted workspace on Linux with Docker Compose and a MongoDB catalog, plus a Google Cloud deployment with a Firestore catalog. A catalog holds workspace configuration and grants. A report source is the database queried by a pipeline. Verify these separately. Keep Atlas, multi-instance operation and any other untested configuration outside the supported matrix until each has its own evidence.

Check a box when the linked PR, test run or release record shows the result. Record the version, environment, expected and actual outcome, and any exclusions. Use synthetic data and redact identifiers and credentials.

## v0.13 Install, upgrade and recovery

[Release and sandbox verification](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.13.0) · [PR #61](https://github.com/Hexcss/mongo-looker-connector/pull/61) · [Installer checks](https://github.com/Hexcss/mongo-looker-connector/actions/runs/49112830813)

The [operator guide](../../deploy/selfhost/README.md) covers a standalone Linux/amd64 installation with a bundled MongoDB 7 catalog. The [lifecycle test](../../tests/selfhost_smoke.py) uses a locally built v0.13.0 candidate, the published v0.12.0 image and a separate read-only MongoDB source over TLS.

- [x] **Install from a release archive.** Check the checksum, use the same immutable image for both services and provision an empty workspace. The test changes the initial password, publishes a pipeline, restarts both services and compares the owner, Looker handoff, field restrictions and ordered rows. Sample data requires an explicit `--demo`. [Installer tests](../../deploy/selfhost/installation_test.py) · [Archive checks](../../deploy/selfhost/release_image_test.py)
- [x] **Recover a locked-out owner.** The [host-only command](../../deploy/selfhost/README.md#recover-the-primary-owner) works after the bootstrap file is gone. It forces a new password and rejects the previous password and owner sessions. [Catalog tests](../../internal/control/mongo_maintenance_test.go) cover unrelated accounts, missing catalogs, wrong keys and interrupted key rotation.
- [x] **Upgrade and roll back.** Interrupt the rollout after the gateway updates. Ordinary startup refuses the mixed versions. A retry and rollback preserve users, roles, connections, ordered pipelines, handoff and field grants. Revoked keys remain denied. A separate local rehearsal also backed up and upgraded the original v0.12.0 demo installer, then recovered its two orders and Looker link after rollback.
- [x] **Restore on an independent host.** Follow the [restore guide](../../deploy/selfhost/README.md#restore-on-another-host) on a fresh machine, compare exact report results with a replacement key and check that retired credentials cannot regain access.

**Separate-host recovery · 13 December 2026.** The [candidate](https://github.com/Hexcss/mongo-looker-connector/commit/305f2287fbca681003bbdd17edd3cac66fcf8fa7) backed up the rotated catalog in 8.78 seconds. After a later publication and key revocation, the test removed the original stack and volume. The archive and private state traveled separately over SSH to a fresh Ubuntu 24.04 x86-64 VM. The test confirmed a different Docker host, an unused Compose project and a new metadata volume. It recreated the independent read-only TLS source from the same synthetic fixture.

The restore started with a 184.94-second-old snapshot. A replacement grant returned `[["z",42],["b",5],["c",5]]` in 14.93 seconds from the start of restore. The restricted field stayed inaccessible and the saved Looker link matched. The one post-backup dataset was absent. The previous owner password, session and reporting keys were denied, including the key revoked after backup. MCP was disabled and its key revoked. Re-enabling the editor required a fresh password. With both services stopped, an incorrect catalog key blocked startup. Restoring the correct key brought back the same restricted results. Timings exclude machine setup, file transfer, source recreation and chart rendering.

**Local recovery drill · 13 December 2026.** After removing the original test volume and moving its state offline, the test restored a 5.7-second-old snapshot to a new project on the same Docker host. The first verified query returned `[["z",42],["b",5],["c",5]]` after 8.4 seconds. The one dataset created after backup was absent as expected. Old sessions and reporting keys failed, the MCP key was revoked and re-enabling the editor did not restore its previous password. A separate restore from the original v0.12.0 demo backup returned the expected amounts of 42.50 and 18 in 8.3 seconds. These timings cover synthetic fixtures and exclude host provisioning, backup transfer and Looker Studio rendering.

## v0.14 Report continuity

[Republishing a dataset or rotating a source](../datasets.md#edit-republish-and-revoke) can invalidate grants. The [generic connector](../looker-studio.md#sandbox-sales-data-source) stores one reporting key per Google user, connector and gateway. Replacing it for one data source can affect others.

- [x] **Show the impact before saving.** List affected datasets, joined collections, changed fields and stale reporting or MCP grants. Flag partial access and warn when a raw collection grant exposes fields excluded from a dataset. Show only dependencies the gateway knows about. Allow an operator to cancel without changing the revision.
- [x] **Validate a report before publication.** Compare proposed fields and types with the current schema. Test the actual reporting path with a date range, a filter-only field, empty results, a type change after the preview window and [result overflow](../query.md#limits). Explain how to fix an incompatible result. Never present a truncated total as complete.
- [x] **Rotate reporting keys.** [MCP keys](../mcp.md) already expire. Add expiry and advance warnings to [reporting tokens](../administration.md#issue-and-revoke-reporting-tokens) with a migration path for existing undated keys. Exercise two data sources sharing one key. Verify the replacement against both before revoking the old key. Require explicit approval of changed grants after a republish. Never carry new fields into an existing grant automatically.
- [x] **Recheck live permissions.** Extend the [cache smoke](../../deploy/sandbox/dataset_smoke.py) and [join smoke](../../deploy/sandbox/joins_smoke.py) across both catalogs. Test joined-source removal, expiry and revocation independently. Warm the cache before each change and verify denial on the next gateway read. Check an unaffected grant still works. Record Looker Studio freshness separately from gateway caching.

### Verification scope

The [gateway tests](../../internal/gateway/publication_test.go) cover field type changes beyond the preview window, empty matches, date and filter-only fields, and oversized publications. The [impact tests](../../internal/gateway/impact_test.go) check role boundaries, joined dependencies and stale grants. The [browser suite](../../frontend/tests/console.test.js) covers cancellation, expiry warnings and explicit reapproval.

The [continuity test](../../deploy/sandbox/continuity_smoke.py) uses a joined dataset and a second independent dataset. The [standalone rehearsal](../../tests/selfhost_smoke.py) runs it through the MongoDB catalog. Both replacement queries returned 42 before the original was revoked. A warm cache did not bypass expiry, revocation or removal of the joined collection. The other dataset remained readable when only the join lost access. The v0.13.0 upgrade and rollback retained the original report rows and grants.

The [v0.14.0 release record](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.14.0) tracks the Firestore sandbox and live Looker Studio verification separately. The shared-key drill runs the connector entry points with two disposable data source configurations and one isolated user property store. The saved Google reports retain their original credentials. A cached Looker chart alone cannot prove a fresh gateway read. Compare visible totals and filter changes with successful gateway queries.

## v0.15 Production operations

The [gateway Terraform stack](../../deploy/terraform/gateway/main.tf) reads sandbox state and defaults to demo sources. The gateway's [health endpoint](../../internal/gateway/server.go) reports process availability. [Request IDs and structured logs](../diagnostics.md) already support tracing individual failures.

- [ ] **Deploy independently.** Provide a Terraform production example with isolated state, explicit sources, identities, secret versions, resource limits and a private gateway. Plan in an empty project without sandbox outputs. Verify anonymous denial, deploy and roll back both services by digest and confirm zero drift. Rehearse restoring the Firestore catalog when a [pinned secret version](../../internal/control/secrets.go) has already been retired.
- [ ] **Protect administration.** Document and test an access policy for a public installation, including an identity proxy with MFA or equivalent protection for administrators. Verify that reporting and MCP clients still use their own scoped credentials and cannot enter the administration UI. Include a team offboarding drill covering sessions and separately issued keys.
- [ ] **Diagnose an outage.** Add bounded readiness checks, per-source connection tests, latency and error metrics, and alerts with recovery instructions. Simulate an unavailable catalog and one unavailable source separately. Confirm the latter leaves unrelated reports usable. Demonstrate alert delivery, request correlation and recovery.
- [ ] **Trace sensitive changes.** Provide an owner-only audit history with retention controls. Record opaque actor or key ID, action, resource revision, outcome, time and request ID. Trace a role change and credential rotation. Revoke a publishing key, confirm its earlier [MCP publication](../mcp.md) remains attributable and verify it cannot publish again. Deny viewers access to the history and exclude secrets, pipeline text and rows.

## v0.16 Provider and viewer tests

| Test surface | Existing evidence | Evidence still needed |
| --- | --- | --- |
| Native MongoDB | [Local query fixture](../../tests/smoke-local.sh) and [standalone TLS source](../../tests/selfhost_smoke.py) | Declare supported versions and repeat the provider checks on each one. |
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
