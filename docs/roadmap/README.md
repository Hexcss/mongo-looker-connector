# Roadmap

**Current release · [v0.17.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.17.0)** · [Delivery history](#delivery-history)

The [standalone installer](../../deploy/selfhost/README.md) supports verified release images, upgrades, rollback, owner recovery, key rotation and backups. The [recovery record](production.md#v013-install-upgrade-and-recovery) includes a restore to an independent host.

## Next milestone

**v1.0.0-rc.4 · In development.** The [publisher website](https://mongo.hexcss.com/) and [registration service](https://github.com/Hexcss/mongo-looker-connector/pull/98) are live. The [privacy policy](https://mongo.hexcss.com/privacy) and [terms](https://mongo.hexcss.com/terms) took effect on December 31, 2026. The [sandbox review hostname](../../deploy/terraform/review-host/README.md) passed DNS verification. [Publisher review](../connector-review.md#register-a-gateway) and a new connector deployment are required to make an origin available. The [gallery packager](../../connector/gallery.py) binds keys to each approval.

The [dedicated Cloud project](../../deploy/terraform/connector/README.md) is linked to the restricted gallery script. [Test version 2](../connector-review.md#data-studio-test) passed a live Data Studio refresh, schema check and PDF comparison. One new Google tester verified 10,000 orders for November and 408 in the filtered chart.

**Google OAuth · January 1, 2027.** Google Auth Platform confirmed the external audience is **In production** and users see the verified, published brand. Script sharing remains restricted. [PR #100](https://github.com/Hexcss/mongo-looker-connector/pull/100) tracks the [data access draft](../connector-review.md#data-access-submission-draft) and [delegated project administration](../../deploy/terraform/connector/README.md#delegate-project-access-management). The live IAM update added one membership. Existing bindings were unchanged and a second Terraform plan found no drift.

The [single-account consent check](../connector-review.md#single-account-consent-check) passed on the restricted deployment. With a fresh grant and no account selector, the popup closed automatically and Data Studio showed the credential form without a reload. The [updated English walkthrough](../connector-review.md#reviewer-walkthrough) captures that return and includes the earlier synthetic sales report and key revocation. The full video and consent excerpt are local and await publisher review. [Website tests](../../frontend/tests/website.mjs) cover copying the original link for a private window and finding [recovery instructions](../looker-studio.md#google-consent-popup).

Google received a [question about using Drive](../connector-review.md#publisher-actions) for the initial review. Acceptance of that delivery method, reviewer access and the sensitive-scope submission remain pending. Confirm production HTTPS and complete [gallery review](../connector-review.md#google-gallery-review) separately. Existing installations retain their connector versions.

**v1.0 · Production acceptance is open.** Use [v1.0.0-rc.3](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v1.0.0-rc.3) for independent testing. The [catalog update](https://github.com/Hexcss/mongo-looker-connector/pull/92) requires a [standalone upgrade](../../deploy/selfhost/README.md#upgrade-and-roll-back). The prerelease notes record the tested build, sandbox results and promotion PRs. Keep each profile's [acceptance evidence](acceptance.md) separate. [Public gallery approval](../connector-review.md) is a separate process.

| Required evidence | Current status |
| --- | --- |
| Independent installation and recovery | An [AI agent in a fresh session](../agent-install.md) or an independent person follows the published guides through a private report, upgrade, rollback and recovery. |
| Four authenticated Google viewers | Four tabs on one account and four reporting keys tested. Distinct accounts and the restricted viewer test remain open. |
| Google Cloud organization | Production plans tested with mocks. Live IAP, enforced MFA, offboarding and three-service rollback remain open. |
| Full disaster recovery | Component drills passed. Time off-site recovery through the first correct refreshed chart and access checks on each profile. |
| Recovery objectives | Record baseline measurements, then obtain approval for maximum downtime and data loss per profile. |
| Human acknowledgement | Automated signals verified. Record a responder acknowledging an actual test alert. |
| Catalog security | [Review outstanding advisories](../../deploy/security/README.md#december-31-catalog-review) and repeat the scan on the exact stable staging build. |

The intended scope is one trusted team per installation. [Editors](../administration.md#manage-team-roles) can work across configured sources. Use separate installations for teams that require isolation. Follow the [production checklist](production.md#v10-release-decision) before promoting either profile.

## After v1.0

These features are proposed for prioritization after production acceptance. No delivery version is assigned. Keep the existing [managed dataset](../datasets.md) and [reporting permission](../administration.md) checks in every workflow.

| Priority | Feature | Outcome |
| --- | --- | --- |
| 🔴 High | Query execution history | Investigate slow queries, errors, cache use and available scan counts by request ID. Keep query values and credentials private. |
| 🔴 High | Query cost protection | Limit runtime and concurrent work per source. Explain when an expensive aggregation is stopped and protect other reports. |
| 🔴 High | Granular source permissions and SSO | Map groups to source access. Apply the same permissions to discovery, preview, Explain, joins, publication and agent actions. |
| 🔴 High | Automatic query drafts | Restore private, expiring drafts after sign-in. Keep them separate from [shared agent drafts](../mcp.md). |
| 🟠 Medium | Dataset version history | Compare and restore earlier pipelines and schemas. Revalidate dependencies, grants and report impact before republishing. |
| 🟠 Medium | Scheduled materialized datasets | Precompute expensive reports, display freshness and handle failed refreshes without exposing restricted fields. |
| 🟠 Medium | Advanced filter pushdown | Run more [chart filters](../looker-studio.md#chart-filter-pushdown) at the source, show where filters run and compare totals against Looker Studio. |
| 🟠 Medium | Dataset ownership and descriptions | Make datasets searchable by purpose and owner. Paginate datasets, grants and keys and show last use where available. |
| 🟠 Medium | Private networking and static IPs | Offer Terraform options for private connectivity and fixed outbound addresses, with costs and teardown instructions. |
| 🟡 Later | Period comparisons | Compare months and years and calculate rolling metrics with explicit calendar and time zone rules. |
| 🟡 Later | Visual query plan | Surface bottlenecks in Explain, distinguish unavailable counters and suggest indexes for review. |
| 🟡 Later | Data quality checks | Flag missing fields, unexpected nulls and schema drift before reports break. |

**Related reporting work.** Expose multiple grouping fields, sums, averages and calculated metrics in the visual builder. Define reusable metrics with formats and aggregation rules. For example, [average order value](../looker-studio.md#sandbox-sales-data-source) uses `SUM(revenueEUR) / SUM(orders)` across groups.

**Larger workloads.** Measure connection reuse and combining identical in-flight reads before adding a shared cache. Use [capacity tests](../capacity.md) to check latency, per-token isolation and immediate revocation.

## Delivery history

| Milestone | Status | Acceptance criterion |
| --- | --- | --- |
| **v0.1 · Core gateway** | [v0.1.0 release record](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.1.0) | A Docker deployment discovers collections, infers schema, and returns expected aggregation results against both MongoDB and the Firestore Enterprise sandbox. |
| **v0.2 · Administration console** | [v0.2.0 release record](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.2.0) | An allowlisted administrator can configure connections, manage secrets, preview queries, and issue or revoke scoped tokens. |
| **v0.3 · Looker Studio** | [v0.3.0 release record](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.3.0) | A user authenticates through the generic Apps Script connector, browses available collections, and builds a report with a date range. |
| **v0.4 · Managed datasets** | [v0.4.0 release record](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.4.0) | An administrator publishes a virtual dataset with a reusable pipeline, stable schema, field restrictions, filters, and permission-aware caching. |
| **v0.5 · Custom aggregations in Looker Studio** | [v0.5.0 release record](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.5.0) | A report author enters a read-only pipeline for an authorized collection during data source setup and charts fields from its output. |
| **v0.6 · Looker Studio setup** | [v0.6.0 release record](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.6.0) | Authors can configure an authorized source in English or Spanish and review the fields it provides before connecting. |
| **v0.7 · Hosted query workspace and teams** | [Release and sandbox verification](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.7.0) | Team members sign in directly, preview rows and fields, publish a saved pipeline and open its configured Looker Studio data source. A fresh self-hosted install initializes its MongoDB catalog. |
| **v0.8 · Authorized joins and Explain** | [Release and verification record](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.8.0) | Editors can join authorized collections and inspect measured scan counts and index use. Published results respect live permissions on both sources. |
| **v0.9 · Analytical workloads** | [Release and benchmark evidence](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.9.0) | Test cross-database reference joins, typed Looker filters, a 30,564-record sales dashboard, bilingual UI and correlated errors. [Benchmark](../sales-benchmark.md) · [Cross-database smoke](../../deploy/sandbox/reference_smoke.py) |
| **v0.10 · Looker Studio sales report** | [v0.10.0 release record](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.10.0) | A private Looker Studio report shows 10,000 sandbox orders and €1,524,015.36. Four tabs on one account verified all 32 regional filter changes. [Benchmark](../sales-benchmark.md#looker-studio-report) · [Implementation](https://github.com/Hexcss/mongo-looker-connector/pull/44) · [Staging](https://github.com/Hexcss/mongo-looker-connector/pull/45) |
| **v0.11 · Agent access through MCP** | [Release and sandbox verification](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.11.0) | Owners manage expiring MCP keys. Agents query granted data and can save drafts or publish selected fields with explicit permission. [Client setup](../mcp.md) · [Sandbox verification script](../../deploy/sandbox/mcp_smoke.py) |
| **v0.11.1 · Security and chart correctness** | [Patch release and sandbox evidence](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.11.1) | Verify the patched Go binary, independent sign-in budgets, aligned chart field batches, exact filters and bounded agent drafts before promotion. |
| **v0.12 · Console design system** | [Release and sandbox verification](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.12.0) | Use the [shared design system](../../frontend/README.md#design-system) across sign-in, the bilingual workspace and administration. Verify mobile navigation, keyboard controls, joins, Explain, publishing, scoped grants, revocation and Looker handoff. [Implementation and checks](https://github.com/Hexcss/mongo-looker-connector/pull/57) |
| **v0.13 · Installation and recovery** | [Release and sandbox verification](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.13.0) | Install from a verified archive, upgrade a populated v0.12.0 installation, recover a locked-out owner, roll back and [restore on an independent host](production.md#v013-install-upgrade-and-recovery). [Implementation](https://github.com/Hexcss/mongo-looker-connector/pull/61) |
| **v0.14 · Report continuity** | [Release and sandbox verification](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.14.0) | [Preview dependencies, validate chart results and rotate scoped keys](production.md#v014-report-continuity). Keep existing credentials during an upgrade and verify replacements on every shared data source before revocation. |
| **v0.15 · Production operations** | [Release and sandbox verification](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.15.0) | [Separate public clients from administration](production.md#v015-production-operations), plan independently, trace changes and rehearse outage recovery and private rollback. |
| **v0.16 · Provider and viewer tests** | [Release and measurements](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.16.0) | [Provider matrix](production.md#v016-provider-and-viewer-tests), [setup checks](../setup-check.md), four tabs on one Google account and four independent reporting keys. Separate viewer accounts remain pending. |
| **v0.16.1 · Access and reporting fixes** | [Release evidence](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.16.1) | [Production checks](production.md#v0161-access-and-reporting-fixes) |
| **v0.17 · Production readiness** | [Release and sandbox evidence](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.17.0) | [Split standalone access, catalog upgrade, release scans, onboarding and recovery](production.md#v017-production-readiness) |

## v0.1 delivery record

| Work | Evidence |
| --- | --- |
| Three protected branches, Apache 2.0, and contribution workflow | [Foundation PR](https://github.com/Hexcss/mongo-looker-connector/pull/1) |
| Bounded aggregation and schema conversion | [Engine PR and race-enabled Go checks](https://github.com/Hexcss/mongo-looker-connector/pull/3) |
| State, registry, database, and read-only runtime identity | [Terraform PR](https://github.com/Hexcss/mongo-looker-connector/pull/4) |
| Named connections, scoped discovery, and versioned HTTP interfaces | [Gateway API PR](https://github.com/Hexcss/mongo-looker-connector/pull/5) |
| Local reporting path | The Docker smoke discovers `analytics.orders`, checks the inferred amount type, reads the known order as `[42,"order-001"]`, and verifies the collection boundary. Run `./tests/smoke-local.sh` to reproduce. |
| Staged image and cloud verification | [Staging promotion, checks, and sandbox evidence](https://github.com/Hexcss/mongo-looker-connector/pull/2) |
| Published version | [v0.1.0 release notes and verified image digest](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.1.0) |

## v0.2 delivery record

| Work | Evidence |
| --- | --- |
| Private browser console, durable managed connections, preview, and token lifecycle | [Implementation PR and CI](https://github.com/Hexcss/mongo-looker-connector/pull/9) |
| Live sandbox verification, immutable image digest, and released source | [v0.2.0 release evidence](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.2.0) |
| Reproduce the workflows | [Administrator guide](../administration.md) and [sandbox smoke script](../../deploy/sandbox/smoke.py) |

## v0.3 delivery record

- The [hosted console](../administration.md) serves the administration UI over HTTPS and exchanges a five-minute ticket for a browser session. The gateway and reporting endpoints remain private.
- The [Apps Script connector](../../connector/Code.gs) implements token authentication, stepped discovery, schema, field selection and report date ranges. Run `node --test connector/connector.test.mjs` for its Apps Script contract tests.
- The [sandbox reporting smoke](../../deploy/sandbox/report_smoke.py) tests the real reporting identity and checks that a single-day range returns only the second order. The [browser smoke](../../frontend/tests/hosted-smoke.js) exercises hosted sign-in, the largest-order preview, replay rejection and sign-out.
- The operator opened the sandbox report with Apps Script deployment version 2 and confirmed that it rendered. The Google-hosted runtime issued nine successful data queries. An independent check verified that November 1 selects the order for 42 and November 1–2 includes the second order for 17. [Implementation](https://github.com/Hexcss/mongo-looker-connector/pull/12) · [Credential and sign-out corrections](https://github.com/Hexcss/mongo-looker-connector/pull/14) · [Sandbox verification](https://github.com/Hexcss/mongo-looker-connector/pull/15)

The [v0.3.1 maintenance release](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.3.1) tracks Firefox compatibility for hosted sign-in and administration requests.

## v0.4 delivery record

- [Managed datasets](../datasets.md) covers publishing an aggregation, declaring stable fields, selecting field grants, and connecting the published view to Looker Studio.
- The [live sandbox verification](../../deploy/sandbox/dataset_smoke.py) exercises distinct token scopes, cached and uncached queries, expiry, revision changes, and source credential rotation. The [release record](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.4.0) links deployment evidence and identifies the tested image.

## v0.5 delivery record

- The [custom aggregation example](../looker-studio.md#enter-a-custom-aggregation) finds the largest sandbox order and demonstrates how a source date selection changes the result.
- The [connector tests](../../connector/connector.test.mjs) cover setup and report requests. The [sandbox reporting check](../../deploy/sandbox/report_smoke.py) verifies the projected field names and exact rows. The [release record](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.5.0) identifies the connector version and tested staging image.

## v0.7 verification

The [workspace smoke](../../deploy/sandbox/workspace_smoke.py) checks typed results, publication, handoff parameters, field restrictions and revocation through the public reporting origin. The [self-hosting guide](../../deploy/selfhost/README.md) covers fresh MongoDB installations. Existing Cloud installations can continue using their Firestore catalog and existing connector deployment. An in-place migration of that catalog is a separate upgrade task.

## v0.8 verification

The [sandbox join check](../../deploy/sandbox/joins_smoke.py) compares preview and reporting rows for the indexed two-collection fixture, checks Explain against the live database and removes a joined collection after warming a dataset cache. The [query guide](../query.md#join-two-collections-and-inspect-an-execution-plan) reproduces the same join in the hosted editor.

## v0.12 verification

The [staging build](https://github.com/Hexcss/mongo-looker-connector/pull/58) served the gateway and console from one image digest. The [release verification](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.12.0) covers Chromium and Firefox, both connector setup pages, scoped reporting, MCP clients and clean Terraform plans. It exercised the handoff URL and a connector query separately. The [release PR](https://github.com/Hexcss/mongo-looker-connector/pull/59) and [CI run](https://github.com/Hexcss/mongo-looker-connector/actions/runs/49107727900) record the tested changes. A fresh operator completing the entire setup on a new host remains to be verified.
