# Production readiness checklist

[Back to the roadmap](README.md) · [Current acceptance record](acceptance.md) · [v0.13.0 baseline](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.13.0)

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

[v0.15.0 release record and live verification](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.15.0) · [Operations guide](../operations.md)

- [x] **Deploy independently.** The [production root](../../deploy/terraform/production/README.md) plans against an empty mocked project with explicit identities, pinned secrets, limits and its own backend. The [private rehearsal](../../deploy/terraform/rehearsal/README.md) exercises the gateway and combined console across both digests. It restores one Firestore connection snapshot to a disabled version, then requires a fresh pin.
- [x] **Protect administration.** Use [sandbox IAM and the loopback launcher](../../deploy/sandbox/README.md). Verify denial with valid reporting and agent keys, deny sessions on disablement and [revoke separately issued keys](../../deploy/sandbox/team_smoke.py). Production IAP and organization-enforced MFA require installation-specific verification.
- [x] **Diagnose an outage.** Trace a catalog outage and a single source failure independently. Check an unrelated report, the recovered probes, the scheduled heartbeat and [both Pub/Sub notifications](../../deploy/sandbox/operations_smoke.py). Human paging depends on the configured recipient.
- [x] **Trace sensitive changes.** [Owner history](../audit.md) covers team roles, reporting credential rotation and [MCP publication after key revocation](../../deploy/sandbox/mcp_smoke.py). Verify attribution, denied retries, retention and exclusion of sensitive payloads.

**Scope of evidence.** The release record is authoritative for the tested digest, rollback, incident delivery and plan results. The personal sandbox does not establish production organization policies, a full-project restore, a live deployment into a second Google Cloud project or a pre-v0.15 public downgrade.

## v0.16 Provider and viewer tests

[Candidate evidence and results](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.16.0) · [Provider contract](../../tests/providers/README.md) · [Report setup](../setup-check.md)

| Test surface | v0.16 release checks | Limits |
| --- | --- | --- |
| Native MongoDB 7.0.25 and 8.0.40 | Separate Docker sources over TLS with read-only identities. Check exact rows, UTC filters, ordered fields, join permissions, Explain, query limits and revocation. | Standalone servers on Linux/amd64. No sharded clusters or other versions. |
| Firestore Enterprise with MongoDB compatibility | Same contract through a private gateway with a separate identity and catalog in the sandbox project. Compare plans using the [provider notes](../../tests/providers/README.md#what-must-pass). | Shared synthetic source. Missing counters stay unknown. Index names and execution plans can differ. |
| MongoDB Atlas | Outside the tested matrix. | Requires a dedicated restricted cluster, SRV/TLS, permissions and credential rotation tests. |
| Looker Studio | [Four tabs](../sales-benchmark.md#verify-a-candidate) on one Google account. Verify eleven numbers per observation during navigation and 32 regional selections. | Account-level caches and viewer credentials may be shared. Tests with four Google accounts remain pending. |
| Reporting API | [Four independent keys](../capacity.md), static and managed connections, cache isolation, narrow grants, exact combined filters, private burst and recovery. | One Cloud Run instance per service. API measurements exclude Apps Script and browser time. |

- [x] **Publish the provider matrix and repeatable checks.** See the release record for per-provider observations and the candidate image.
- [x] **Check the saved pipeline handoff.** Verify the HTTPS origin, package, deployment ID, scoped fields and filters. Open the saved pipeline without retyping the query in Looker Studio.
- [x] **Define the capacity test.** Set targets in advance. Separate initial navigation, first selections and repeat selections. Record sample counts, median, p95, timeouts, cache outcomes, connection counts and resource usage. Keep the bounded burst on the private rehearsal stack.
- [ ] **Test distinct viewers.** Use a private report copy with viewer credentials, four authorized Google accounts and separate keys. Repeat the concurrent regional selections. Verify 10,000 orders and €1,524,015.36 overall, then [408 orders and €62,215.17](../looker-studio.md#sandbox-sales-data-source) for North, web, November 1–15. Restrict one viewer and verify a fresh gateway request denies the field while other viewers retain access.
- [ ] **Repeat first-time authorization.** Use the [independent installation guide](../agent-install.md) to configure HTTPS, package the connector, complete first-time Google consent with the account holder, test a scoped key, build a chart, update the deployment and refresh. The existing sandbox authorization covers a returning operator.

## v0.16.1 Access and reporting fixes

[Patch verification](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.16.1) · [Upgrade and recovery](../../deploy/selfhost/README.md) · [Operations](../operations.md)

- [x] Reject stale team changes, resets and first-time key grants. Test credential expiry and cross-instance revocation after a replica-set election.
- [x] Compare ordered preview and chart results, mixed-type samples and BSON filter eligibility. Reject mismatched connector columns.
- [x] Separate MCP credential and grant status, document draft retry results and cover the independent audit alert in Terraform tests.

Repeat the access and delivery checks with the production identity provider, database topology and on-call channel. The single-account viewer limitation above still applies.

## v0.17 Production readiness

[Release evidence](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.17.0) · [Compatibility](../operations.md#release-compatibility) · [Security policy](../../SECURITY.md)

- [x] [Standalone lifecycle](../../tests/selfhost_smoke.py) covers a private admin port, reporting-only requests, recovery with retired keys denied, interrupted upgrade, public shutdown on rollback and re-upgrade from the previous release. Restore both the previous 7.0.25 catalog snapshot and a new 7.0.50 snapshot in disposable volumes.
- [x] [Release checks](../../deploy/security/README.md) verify Go, npm, the frontend, the archived gateway and the reduced catalog image. Publish three CycloneDX inventories with the exact archive checksum and security summary. Inspect lower-severity findings on each build.
- [x] [First chart](../setup-check.md) uses isolated orders and exact date totals. [Production recovery](../../deploy/terraform/production/README.md) covers a temporary, matching operator and a revision-checked owner reset with automated contract tests.
- [ ] Before approving either profile, test a fresh agent-led or human-led installation, complete Google consent and exercise a real HTTPS report. Repeat the four-account test above, measure sustained demand and record the deployment limits.
- [ ] Before approving Cloud, run the **production** root in a separate project. Test IAP and enforced MFA, bootstrap closure, owner lockout, offboarding and three-service rollback. A sandbox IAM deployment and a two-service private rehearsal do not cover those conditions.
- [ ] Set maximum acceptable downtime and data loss for each profile. Time full isolated recovery through the first correct chart, verify old sessions and keys stay denied and confirm an on-call person receives and acknowledges an alert. Rehearse catalog loss independently of a single-connection repair.

## v1.0.0-rc.1 Independent verification

[Baseline measurements, test boundaries and owners](rc1.md) · [v1.0.0-rc.1](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v1.0.0-rc.1) with the final staging evidence

The prerelease is for independent testing. Before promotion, verify the first authenticated operation on a fresh Firestore deployment, repeat the sustained and recovery tests on the staging digest, and check [managed connection growth](../capacity.md#sustained-filtering) against the original 240. The remaining operator and organization checks gate general availability.

- [x] Run [sustained concurrent API filters](../capacity.md#sustained-filtering) on synthetic fixtures. Record timings and cache accuracy separately from browser rendering.
- [x] Rehearse losing the standalone catalog and private state on a disposable host installation. Restore to a new volume and compare scoped connector results and revoked credentials.
- [x] Rebuild a reviewed report in a separate empty Firestore catalog on the private sandbox. Check the old password, session, reporting keys and grant approval.
- [ ] Agree recovery targets for each profile. Include source recovery, off-site transfer, host preparation, routing, human alert acknowledgement and an actual refreshed chart in the acceptance timings.
- [ ] Complete the independent installation, viewer and organization project checks above. Record any limits on the proposed production workload.

## v1.0.0-rc.2 Standalone catalog

[RC2 verification and build identity](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v1.0.0-rc.2) · [Scan scope and residual findings](../../deploy/security/README.md#catalog-findings) · [Upgrade procedure](../../deploy/selfhost/README.md#upgrade-and-roll-back)

- [x] Rebuild the pinned MongoDB 7.0.50 image with checksummed security packages. Keep an inventory of each runtime binary's package and require core package coverage.
- [x] Add an RC1 migration to the lifecycle suite. Exercise backup, restore, interruption, retry, rollback and re-upgrade while verifying the running image ID.
- [ ] Recheck outstanding library advisories against the supported Ubuntu indexes for each release. Record remaining exposure before approving general availability.

## v1.0.0-rc.3 Catalog updates and installation guidance

[Release evidence](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v1.0.0-rc.3) · [Catalog checks](../../deploy/security/README.md#december-31-catalog-review) · [Independent installation](../agent-install.md)

The RC3 lifecycle suite exercises paired restores, interrupted upgrades and rollback from RC2, v0.17.0 and v0.16.1. Record actual deployment, scan and recovery outcomes in the prerelease notes. These checks cover the candidate. Keep the independent installation, first consent, four viewers, organization controls, full recovery, approved targets and human paging open for stable v1.0.

## v1.0 Release decision

Use the [seven acceptance checks](acceptance.md) for both profiles. Complete the independent exercises on the build intended for promotion. Record the approved recovery objectives alongside the measured results.

- [ ] An AI agent in a fresh session or an independent person follows only the published instructions to install, connect a source, publish a scoped report, upgrade, recover and roll back. Repeat for each supported deployment profile. Link the evidence above and list any remaining exclusions.
- [ ] Publish the API and catalog compatibility policy, supported upgrade paths, connector versions, release checksums, dependency inventory, vulnerability reporting process and operator guidance on backups, access and data retention.
- [ ] Follow the [release workflow](../../AGENTS.md#branches-and-commits). Run CI, dependency and image scans, authenticated sandbox checks and Terraform drift checks. Verify the release tree against staging and record the tested commit and deployed image digest. Hold the release for incorrect totals, unauthorized data access, unrecoverable state or a failed required check.
