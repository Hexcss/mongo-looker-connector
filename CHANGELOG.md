# Changelog

## 1.0.0-rc.4 (unreleased)

- Launch the [publisher website](https://mongo.hexcss.com/) with setup, support, approved policies and live DNS registration. Host it independently of reporting and administration.
- Add an isolated Terraform root for the sandbox reporting hostname and support an explicit gcloud operator when reviewing and packaging registrations.
- Review gateway requests before including them in the [gallery package](docs/connector-review.md). Check DNS again at build time and require fresh credentials for a new registration. Keep direct gateway and private IAM deployments independent.
- Prepare an external-request-only manifest and a checker for the public website and Apps Script files. Google approval is pending.
- Provision a [dedicated Google Cloud project](deploy/terraform/connector/README.md) for the gallery connector and verify the packaged Apps Script against the registered sandbox gateway with a short-lived sales key.
- Let publishers [delegate project access management](deploy/terraform/connector/README.md#delegate-project-access-management) through Terraform while preserving existing grants and deployments.
- Answer Data Studio's debug permission check explicitly. Reporting users continue to see actionable errors without stack traces.
- Add a copyable link for private-window setup when the shared connector is listed and explain [how to resume after a Google consent popup error](docs/looker-studio.md#google-consent-popup).
- Test upgrades from RC3 and remove disposable Docker networks between standalone migration tests.

## [v1.0.0-rc.3](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v1.0.0-rc.3) (prerelease)

- Refresh glibc, curl, the GCC runtime and Kerberos in the standalone MongoDB catalog. Use the [upgrade procedure](deploy/selfhost/README.md#upgrade-and-roll-back) to replace an existing catalog image. The gateway API and Firestore catalog are unchanged.
- Test upgrades and restores from RC2. Require the [catalog scan](deploy/security/README.md#december-31-catalog-review) to include the RTMP, PCRE2 and Zstandard libraries.
- Add an [agent installation guide](docs/agent-install.md) and separate [public gallery requirements](docs/connector-review.md) from private connector setup.

## [v1.0.0-rc.2](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v1.0.0-rc.2) (prerelease)

- **Standalone installations require an [upgrade](deploy/selfhost/README.md#upgrade-and-roll-back) to replace the catalog image.** MongoDB remains at 7.0.50. The new image patches its Ubuntu dependencies and contains only the tools and libraries needed by the installer, database and cold backups.
- Verify that the running catalog uses the replacement image even when the database version is unchanged. Keep it through a gateway rollback. Include RC1 in the automated restore and interrupted upgrade tests.
- Require scanner coverage of the database, shell, core libraries and backup utilities. [Review the remaining findings](deploy/security/README.md#catalog-findings) and available fixes in the release inventory.

## [v1.0.0-rc.1](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v1.0.0-rc.1) (prerelease)

- Check Firestore reads, a disposable atomic write and authenticated proxy access before serving traffic. Cloud operators should run `terraform init` and allow 210 seconds for the initial grant wait. [Diagnose startup delays](docs/operations.md#firestore-startup).
- Reuse managed MongoDB clients across requests with the same source revision and credential. Recheck the credential even on a cached dataset read. Bound idle retention and [measure connection reuse](docs/capacity.md#sustained-filtering).

- Recognize release candidate tags in the standalone installer and release checks. Keep the private administration and reporting listeners separate when rolling back to v0.17.0.
- Exercise [sustained four-reader filtering](docs/capacity.md#sustained-filtering) on standalone and cloud fixtures. Test [full standalone catalog loss](deploy/selfhost/README.md#test-a-candidate) through the connector over local HTTPS.

## [0.17.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.17.0)

- **Standalone upgrade requires a proxy check.** Pause forwarding, [back up and upgrade](deploy/selfhost/README.md#upgrade-and-roll-back). The old public port serves only reporting and MCP. The private console moves to 8093 by default. Rolling back disables public reporting until you upgrade again.
- Build the reduced MongoDB 7.0.50 catalog locally with Docker BuildKit. Migrate paired 7.0.25 backups and keep the patched catalog during a gateway rollback.
- [Recover a Google Cloud owner](deploy/terraform/production/README.md) using the temporary matching identity. The example uses the measured single-instance settings.
- Verify [first-chart totals](docs/setup-check.md) against an isolated fixture. The workspace explains how to set up a missing public MCP origin.
- Check the release archive, Go and npm dependencies, both runtime images and dependency inventories in CI. Use the [private reporting channel](SECURITY.md) for security issues.

## [0.16.1](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.16.1)

- Protect team changes, password resets and new reporting and MCP grants against stale approvals. Existing reporting keys retain their scopes. API clients must now send the [reviewed revisions](docs/api.md).
- Expire temporary credentials and activation sessions after 24 hours. Reset unused temporary passwords issued before upgrade. Require primary reads and journaled majority writes for [MongoDB catalogs](deploy/selfhost/README.md).
- Match workspace and published row ordering, infer types from the same sample and limit suggested comparisons to supported BSON types. Both connector variants reject mismatched report columns.
- Distinguish stale MCP grants from key status, document draft retries and alert independently on incomplete audit writes.

## [0.16.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.16.0)

- Check a Looker Studio [deployment, saved pipeline and scoped grants](docs/setup-check.md) before building a chart.
- Run the same [provider checks](tests/providers/README.md) on native MongoDB 7.0.25 and 8.0.40 over TLS and a separate Firestore Enterprise gateway. Compare field order, filters, joins, Explain, query limits and revocation.
- Verify [four-tab chart accuracy and render times](docs/sales-benchmark.md#verify-a-candidate) separately from [four-key API latency](docs/capacity.md). Separate Google viewer accounts remain unverified.
- Inspect [source connection pool counts](docs/diagnostics.md#source-connections-under-load) for static and managed connections. The counters exclude endpoint names and catalog clients.

## [0.15.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.15.0)

- Deploy a [production workspace](deploy/terraform/production/README.md) independently with private gateway IAM, IAP for administration, pinned sources, a separate Firestore catalog and explicit service limits.
- **Sandbox sign-in changes.** Use the [local launcher](deploy/sandbox/README.md) for operator or team access. Existing Looker Studio and MCP clients keep the reporting URL and scoped keys. The public URL no longer serves the console.
- Test a source from **Connections**. Review catalog health, recent changes, actor IDs and retention in the owner-only **Operations** page. Both catalog backends support the [audit history](docs/audit.md).
- Monitor private readiness, latency, HTTP errors and dependency failures. Route notifications to Pub/Sub and optional on-call channels. Follow the [recovery and rollback guide](docs/operations.md) before downgrading. Combined images predating v0.15 cannot serve the public reporting-only command.

## [0.14.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.14.0)

- Preview the datasets, joins, schema changes and reporting or MCP grants affected by an edit. Owners can see partial access and direct collection grants that expose additional fields.
- Validate a publication against the chart query, including values beyond the sample. Try a date range and filter-only fields in the console. Publication now rejects incompatible values and oversized results.
- Set an expiration on new or existing reporting keys. Rotate with an overlap period, review changed grants explicitly and test each data source before revoking the original. Existing undated keys keep working.
- Upgrade a standalone installation from v0.12.0 or v0.13.0. [Upgrade and rollback guide](deploy/selfhost/README.md)

## [0.13.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.13.0)

- Install the standalone gateway and console from a checksum-verified Linux/amd64 image. Select `--demo` explicitly for a local build with sample data. Restarts preserve ports and Looker Studio settings.
- Upgrade a running v0.12.0 installation, retry a partial rollout or roll back both services using their recorded image IDs.
- Recover the primary owner and rotate the MongoDB catalog key from the installation host. [Back up and restore](deploy/selfhost/README.md#storage-and-recovery) to a fresh volume with prior sessions and keys invalidated, secondary accounts disabled and agent drafts cleared.

## [0.12.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.12.0)

- Redesign sign-in and the console with Radix Themes controls, Lucide icons and locally hosted Inter. Share the reporting mark across sign-in, the console and the Looker Studio connector package.
- Keep the query, stage builder and results together. Collapse the sidebar or stage builder for more room, use line numbers to navigate JSON and switch between rows and field types above the results.
- Open the full navigation menu on phones and review grants, expirations and account roles in labeled rows. Improve keyboard navigation, Spanish labels and password visibility controls.

## [0.11.1](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.11.1)

- Build the gateway with Go 1.26.12 and patched networking, cryptography and OpenTelemetry modules.
- Isolate login throttling by client and account, and bound MCP authentication work while checking live credentials.
- Preserve sparse chart field types and align field batches for published datasets. Enforce exact text filters and identify fields that need a normalizing projection.
- Attribute agent drafts to the creating key, limit open drafts per key and workspace, and let editors discard a draft after its source changes.
- Honor per-database timeouts on reference reads. Validate the selected output when publishing through MCP and give the catalog write its own time budget.

## [0.11.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.11.0)

- Connect MCP clients to the gateway with expiring, revocable keys. Workspace owners can enable access, manage keys and copy Claude Code or Codex setup instructions.
- Discover collections, run bounded queries and inspect index usage using existing gateway permissions. Keys with explicit authoring grants can save drafts for team review or publish new datasets with selected output fields. [MCP guide](docs/mcp.md)

## [0.10.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.10.0)

- Publish a Looker Studio sales dataset from the sandbox ledger with order counts and euro revenue by day, region and channel. The publisher checks filtered totals and can issue a credential restricted to the six report fields.
- Remove the synthetic sales dashboard from the gateway console. Existing console bookmarks for that page now open the pipeline workspace.
- View November sales in the sandbox's private Looker Studio report with region and channel filters. Four simultaneous tabs on one Google account verified all 32 regional filter changes. After the first wave, updated chart values were visible in 1.02 s at the median and 1.23 s at p95. [Browser samples, fixture totals and reporting API timings](docs/sales-benchmark.md#looker-studio-report)

## 0.9.0

- Join a bounded reference collection across authorized databases and continue filtering, grouping and sorting the result. Inspect the base and reference reads in Explain.
- Explore five sales aggregations across orders, customers, products and order lines in the hosted dashboard. Seed a reproducible 30,564-document workload and measure browser and query latency.
- Push supported Looker inclusion filters down to raw and published pipeline outputs with typed values and field grants.
- Switch the hosted workspace and sign-in between English and Spanish. Trace actionable errors through the hosted console, Looker Studio connector and gateway using one request ID.

## [0.8.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.8.0)

- Build same-database equality joins with authorized collections in the pipeline editor, including field suggestions and an option to unwind matches into rows.
- Inspect the indexes used, documents examined and index entries examined for a bounded pipeline using the source database's execution statistics.
- Recheck every saved join dependency before returning dataset results, including cached results. The sandbox ships a two-collection indexed fixture.

## 0.7.0

- Build an aggregation in the hosted query workspace with a stage builder, field suggestions and a typed preview. Save it as a dataset and open its preconfigured Looker Studio source.
- Sign in directly, change passwords and manage owner, editor and viewer accounts. New self-hosted installations initialize a MongoDB catalog and generate the primary owner's first-use password.
- Configure the generic Looker Studio connector with a registered gateway URL and a field-scoped reporting key. The private IAM connector remains available for existing reports.

## [0.6.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.6.0) · 2026-11-28

- Refresh the connector card, reporting-token help and native Looker Studio setup controls.
- Open published datasets directly, configure collections and custom pipelines in English or Spanish, and review the available output fields before connecting.

## [0.5.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.5.0) · 2026-11-27

- Enter a read-only MongoDB aggregation pipeline while configuring a raw collection data source in Looker Studio. The connector discovers fields from the aggregation output and uses the saved pipeline for chart queries.
- Optionally select a source date field to apply the report's UTC date range before aggregation.

## [0.4.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.4.0) · 2026-11-27

- Publish virtual MongoDB datasets with reusable pipelines, explicit typed schemas and field-scoped reporting grants.
- Discover published datasets in the existing Looker Studio connector and query them with date ranges or typed equality filters through the gateway.
- Cache authorized dataset queries for up to 60 seconds, with separate entries for each reporting token and request.

## [0.3.1](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.3.1) · 2026-11-27

- Preserve the same-origin information Firefox needs for console sign-in, preview and sign-out.

## [0.3.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.3.0) · 2026-11-27

- Serve the admin console at a permanent HTTPS address with short-lived, single-use sign-in and a secure browser session.
- Connect Looker Studio to a private gateway with a scoped reporting credential and a dedicated Google reporting identity.
- Filter reports by inclusive UTC calendar dates on a BSON date field and test the result against dated sandbox orders.

## [0.2.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.2.0) · 2026-11-27

- Add a private administration console for managing connections, rotating credentials, and previewing up to 50 aggregation rows.
- Issue one-time reporting credentials scoped to specific connections, databases, and collections. Changes and revocation take effect on subsequent requests.
- Provision a dedicated configuration database, managed secret, and Google-authenticated console login through Terraform.

## [0.1.0](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.1.0) · 2026-11-27

- Discover allowlisted MongoDB connections, databases, and collections with the Go HTTP API.
- Sample aggregation results to infer a tabular schema and run bounded read-only reports with ordered output fields.
- Run the synthetic MongoDB demo with Docker Compose or deploy an IAM-protected Cloud Run gateway and Firestore Enterprise fixture through Terraform.
- Establish the Apache 2.0 project, three-branch release workflow, and [public roadmap](docs/roadmap/README.md).
