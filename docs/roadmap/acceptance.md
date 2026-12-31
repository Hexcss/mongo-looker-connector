# v1.0 acceptance record

[Roadmap](README.md) · [Production checklist](production.md#v10-release-decision) · [RC3 release evidence](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v1.0.0-rc.3) · [RC3 security changes](https://github.com/Hexcss/mongo-looker-connector/pull/92)

**Stable promotion is pending.** The [December 31 catalog review](../../deploy/security/README.md#december-31-catalog-review) supersedes the earlier local scan. The measurements below are the December 23 baseline. Keep evidence for each profile separate. A local candidate run can identify issues before staging. Repeat the required checks against the exact release artifacts.

## What we verified

| Environment | Result | Boundary |
| --- | --- | --- |
| Standalone RC3 on Linux/amd64 | [First chart helper](../../tests/providers/check.py) verified totals of 59 and 42, reporting isolation and revocation. [Disaster drill](../../tests/selfhost_disaster.py) restored the expected connector results after removing the catalog, host state and synthetic TLS source. | Same Docker host, local HTTPS and Node running connector code. No Google consent or browser rendering. |
| Standalone migrations | [Lifecycle tests](https://github.com/Hexcss/mongo-looker-connector/blob/3a1e4d59513770a1fd0517882e687b012cbbcaf0/tests/selfhost_smoke.py) passed for v0.16.1, v0.17.0 and RC2. Each exercise restored a paired backup, interrupted the upgrade, retried it, rolled back and upgraded again while checking users, grants and report results. | Automated local runs with disposable data. Independent installation remains open. |
| RC2 on the permanent sandbox | All three Cloud Run services ready on the [published digest](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v1.0.0-rc.2). [Setup check](../../deploy/sandbox/setup_check.py) compared private and public schemas, validated the handoff against the configured deployment ID, checked field restrictions and verified revocation of the temporary key. | Reporting API returned 10,000 orders and €1,524,015.36 for November. North, web, November 1–15 returned 408 orders and €62,215.17. No new Google viewer session. |
| Production Terraform | Validation, [11 mocked plans](../../deploy/terraform/production/plan-tests) and nine bootstrap tests passed. | The sandbox uses IAM. No organization was visible to the configured cloud account. Live IAP and MFA remain open. |

### Catalog review

Rescanned the verified RC2 archive and matching catalog image with the December 23 Trivy database. The December 14 inventory recorded 17 medium and three low findings. The updated database reported 46 medium and four low against the same image. [PR #92](https://github.com/Hexcss/mongo-looker-connector/pull/92) updates six installed libraries and verifies upgrade from RC2. [Scan comparison and residual risk](https://github.com/Hexcss/mongo-looker-connector/blob/3a1e4d59513770a1fd0517882e687b012cbbcaf0/deploy/security/README.md#december-23-catalog-review) · [PR verification run](https://github.com/Hexcss/mongo-looker-connector/actions/runs/51264757714)

The local candidate removed all 28 findings with listed fixes. **19 medium and three low remain** across 19 advisories. Neither image reported HIGH or CRITICAL findings. Recheck signed Ubuntu indexes, scan the final archive, review the open findings and retain the release inventories before approval. Keep the raw reports private.

## Independent operator

For each profile, use an [AI agent with a clean context](../agent-install.md) or an independent person following the published instructions without coaching. A separate human installer is optional. Record which steps needed a human and distinguish owner approvals from undocumented help. Record the version, digest, provider, unexpected steps and outcome. Keep identities, account links, secrets and raw logs out of the public record.

1. Follow the [standalone](../../deploy/selfhost/README.md) or [organization cloud](../../deploy/terraform/production/README.md) guide on a clean installation. Use an isolated, independently recoverable TLS source with the [two synthetic orders](../setup-check.md#independent-google-cloud-installation). The interactive helper removes its temporary state when it exits.
2. Use a dedicated test identity for [first-time Google consent and publication](../setup-check.md#package-and-deploy). With a scoped key and real reporting HTTPS, check 59 overall and 42 for November 1. Update the connector on the same deployment ID. Confirm a fresh gateway request and correct visible chart after refresh.
3. Use a populated prior release for the upgrade and rollback exercise. Back up, upgrade, verify, roll back and re-upgrade before the disaster drill. A restored standalone snapshot has no previous release pointer. Preserve revoked access and verify both private and public listeners at each step.

## Four Google viewers

Use a private report copy with **Viewer's credentials**. Create four separate browser profiles with four authorized Google accounts. Record consent for each. Issue four expiring, distinct reporting keys limited to the [six sales fields](../../deploy/sandbox/sales_report.py). Avoid accounts with unrelated reports on the same gateway.

1. Run the [nine waves](../sales-benchmark.md#verify-a-candidate) and validate the 36 observations with `viewer_check.py`. Record p95, timeouts and incorrect totals. The verifier checks the numbers and timing. The report owner must independently attest to four separate identities.
2. In each profile check both sales totals above. Use fresh requests to rule out stale chart data.
3. Replace one viewer's key with a grant that omits `revenueEUR` and revoke their earlier key. Verify an allowed order-count read, a denied revenue request and successful revenue reads for the other three viewers. Record redacted request IDs and results. Revoke all test keys and verify denials before closing the drill.

## Organization deployment

Use a dedicated billing-enabled organization project, regional image by digest, separate state bucket, pinned source credential, allowed group, excluded identity and on-call destination. Follow the [production Terraform guide](../../deploy/terraform/production/README.md). Confirm MFA enforcement independently of IAP membership. Test excluded access, owner lockout and recovery, removal of both bootstrap grants, offboarding and key revocation. Roll all three services back and forward. Verify traffic, unchanged reporting origin, access checks, correct totals and zero drift.

## Recovery and paging

| Profile | Measured baseline | Full recovery | Maximum downtime (RTO) | Maximum data loss (RPO) | Human acknowledgement |
| --- | --- | --- | --- | --- | --- |
| Standalone | RC3 local drill, 23.009 s from outage to connector, 5.313 s archive age at outage | Pending | Awaiting approval | Awaiting approval | Pending |
| Google Cloud | RC2 private rehearsal, 55.05 s to scoped API reads in an empty provisioned catalog, 2.57 s definition age | Pending | Awaiting approval | Awaiting approval | Pending |

Both exercises deliberately omitted one publication made after the checkpoint. Snapshot age alone does not establish how much work was lost. Set objectives after measuring the full path and obtain approval per profile before judging acceptance.

1. Agree on a drill window and responder. Use an isolated installation and synthetic data. Record all timestamps in UTC. Back up the source, catalog and protected configuration separately. Preserve the revocation log outside the failed installation. Make a later publication and revoke a key.
2. Start the clock at service loss. Include detection, fresh host or isolated project preparation, off-site transfer, [standalone restore](../../deploy/selfhost/README.md#restore-on-another-host) or [cloud rebuild](../../deploy/terraform/production/README.md#rehearse-alerting-and-full-catalog-recovery), source recovery, credential replacement and test DNS or HTTPS routing.
3. Record alert detection, delivery, human acknowledgement and clearance. For [standalone monitoring](../../deploy/selfhost/README.md#monitor-the-installation), point the test monitor at a missing snapshot marker with a positive age limit, then restore its valid path. For cloud, exercise source, catalog and incomplete-audit alerts separately. Save a redacted incident reference and acknowledgement time. Automated delivery alone leaves this check open.
4. Confirm superseded passwords, old sessions, revoked keys and restricted fields stay denied. Verify new grants and exact filtered and unfiltered totals. Record the first correct refreshed chart with a fresh gateway read. Stop the timer once both the chart and access checks pass.
5. Record the last recovered checkpoint, missing edits, reconciled changes and any unrecovered interval for both source and catalog. Record who approved each objective by role, approval date, measured result and pass or fail. Repeat after any failed check.

## Decision

Link redacted evidence for each outstanding check, identify the tested staging revision and digest, and follow the [release decision](production.md#v10-release-decision). Keep unsupported profiles explicit. A successful CI run cannot establish operator, viewer or responder participation.
