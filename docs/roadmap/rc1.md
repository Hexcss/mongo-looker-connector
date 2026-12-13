# v1.0.0-rc.1 verification baseline

These measurements predate the Firestore startup check and managed client reuse. See the [v1.0.0-rc.1](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v1.0.0-rc.1) prerelease notes for the retest on the staging image. Use the outstanding independent checks below for the stable release decision.

[Roadmap](README.md) · [Production checklist](production.md) · [Tested build](https://github.com/Hexcss/mongo-looker-connector/commit/445747de3ed6f8e1a69e9a842dd43fed2a6973bb) · [Current release](https://github.com/Hexcss/mongo-looker-connector/releases/tag/v0.17.0)

**13 December 2026 · Initial run.** The two proposed deployment profiles serve one trusted team per installation. The permanent sandbox ran v0.17.0 during this test. A separate IAM-private sandbox ran the candidate. No production service or public release changed.

## Candidate identity

| Artifact | Verified SHA-256 |
| --- | --- |
| Local Linux/amd64 archive | `69b829b01a11eb9c1ded0fb71f021c06f22d34c04b34f8e1a5353ae32c3dd21d` |
| Local gateway image ID | `5ad9218c0a0c8983b18eeed5580a3ea0b59118ccceb0e5c4028fc590f90a84d6` |
| Private rehearsal registry manifest | `eccb3465cbb426fb76e1de523469659fdf8a8fd5c4d85bbddd568c182c9efc76` |

The [security checks](../../deploy/security/README.md) passed for this archive. Go source and binary scans and npm audit were clear. Trivy found no high or critical issues. The catalog still had 126 medium and 19 low findings. Gateway and frontend inventories had zero findings. Track the remaining catalog updates and rescan the exact staging archive before publication.

## Sustained filtering

Each [six-minute run](../capacity.md#sustained-filtering) used four temporary reporting keys, 61 concurrent selection changes and one immediate repeat per selection. The fixture contained 10,000 synthetic orders. All three runs matched field order, every bucket, integer-cent totals, overlap and cache behavior with zero unexpected errors. A first read must miss and meet p95 ≤ 5 s. A repeat must hit and meet p95 ≤ 2 s.

| Environment | Correct calls | First median / p95 | Repeat median / p95 |
| --- | ---: | ---: | ---: |
| Candidate on standalone MongoDB 7.0.25, loopback | 488/488 | 53.84 / 68.62 ms | 2.69 / 3.85 ms |
| Candidate on private Cloud Run, managed Firestore source | 488/488 | 321.00 / 395.32 ms | 131.67 / 159.07 ms |
| v0.17.0 public sandbox over HTTPS | 488/488 | 225.57 / 273.41 ms | 132.45 / 157.32 ms |

Standalone and public runs used the territory join across databases. The private gateway used a single managed endpoint without that join. Each run had 244 misses and 244 hits. The standalone managed pool peaked at four connections and ended at zero. All 488 public samples mapped to one gateway instance with peak one-minute means of 1.67% CPU and 9.53% memory. All 488 private samples mapped to one gateway instance with peak one-minute means of 1.85% CPU and 8.55% memory. Its managed pool peaked at four, created 240 connections between the first and last observed counters, and ended at zero open. Monitor connection churn before increasing traffic. The seven one-minute windows include concurrent activity.

The short sandbox comparison also passed 64/64 static and managed reads and rejected a restricted revenue field. Both connector paths returned the same scoped schema. The public reporting proxy returned 10,000 orders and €1,524,015.36 for November, then 408 orders and €62,215.17 for North, web, November 1–15. These measurements cover the API and this workload only. Independent browser rendering, longer traffic patterns and maximum capacity remain open.

## Recovery observations

No downtime or data-loss thresholds have been approved. These are individual observations on small fixtures. Snapshot ages reflect just these runs. Measure the actual backup interval separately.

| Profile | Recovery point | Timed endpoint | Boundaries |
| --- | --- | --- | --- |
| Standalone candidate | Cold archive 5.09 s old at teardown. Backup took 8.89 s. | 16.14 s from teardown to correct connector results. From restore start, 8.64 s to finish the command, 12.59 s to the API and 14.93 s to connector results. | Same Docker host with images and seed files already available. No host provisioning, off-site transfer, Google rendering or DNS cutover. |
| Cloud candidate | Reviewed definition 9.90 s old when the outage simulation began. | 52.13 s from the start of the outage apply to exact fresh and cached scoped API results, including 10.35 s to rebuild records after readiness. | Two private services, a pre-provisioned empty catalog, surviving synthetic source, separate secret versions. No regional outage, Firestore point-in-time restore or Google rendering. |

**Standalone.** The [disaster test](../../tests/selfhost_disaster.py) removed the original catalog volume, host state and synthetic TLS source. The new project restored the paired backup, rebuilt the source and verified the saved handoff through `Code.gs` in Node over local HTTPS. Rows were `[["z",42],["b",5],["c",5]]` and the scoped connector returned only `[42,5,5]`. The prior owner password and session, three old reporting keys and agent access stayed invalid. The editor stayed disabled. A missing backup marker triggered the expected failure. The [lifecycle test](../../tests/selfhost_smoke.py) also passed interruption, upgrade, rollback and re-upgrade from v0.16.1 and v0.17.0.

**Cloud.** A disposable copy of the [rehearsal root](../../deploy/terraform/rehearsal/README.md) added a second Firestore catalog and a dedicated conditional writer grant. The gateway first pointed at an unavailable catalog, then at the empty second catalog. The original stayed isolated from traffic. Rebuild used a new owner password and session, the reviewed connection and pipeline, a new Secret Manager version and a new field grant. Scoped totals were 59 and 42. The previous password, session, revoked key and previously valid key failed with HTTP 401. Stale grant approval failed with HTTP 409. Both recovery exercises intentionally omitted one publication created after the recovery point. Keep revocation evidence and reconcile later edits before reopening traffic.

**Operations.** During initial cloud provisioning two readiness checks returned HTTP 503 and one grant attempt failed with `audit_unavailable`. Without any configuration change the authenticated write, query and revocation checks subsequently passed. Require successful authenticated writes and reads before admitting traffic. Separate drills confirmed the expected catalog and source 503s, subsequent readiness, retired-pin replacement and scheduled HTTP 200. The startup catalog alert arrived at Pub/Sub. The first deliberate catalog outage occurred inside the five-minute notification limit and the check timed out waiting for a separate notification. The source notification arrived. Repeating the outage after the cooldown produced a fresh catalog notification. Both incident checks correlated failure and recovery with four gateway request IDs. Human acknowledgement is still open. Rolling both private services back to v0.17.0 and forward to the candidate preserved the restored owner, grant and exact totals. Retired credentials stayed blocked. The final rehearsal plan had zero drift.

**Cleanup.** The temporary root started empty. Terraform removed all 15 rehearsal resources and the follow-up teardown plan was empty. Permanent services, databases, secret names, service accounts and project IAM matched the original inventories. The two report totals were unchanged and all three permanent Terraform plans showed zero drift. The private candidate image remains available by digest.

## Who needs to verify the remaining items

| Owner | Evidence needed before general availability |
| --- | --- |
| New operator | Follow the [installation](../../deploy/selfhost/README.md) and [cloud](../../deploy/terraform/production/README.md) guides independently, authorize Google for the first time, publish a scoped chart over real HTTPS, update the connector and refresh. Record any undocumented steps. |
| Report owner and four authorized viewers | Use a [private report copy](../sales-benchmark.md#concurrent-filter-changes), separate Google identities and four separate viewer keys. Check totals, timings and denial for just the restricted viewer. |
| Cloud administrator | Supply a dedicated organization project, region, billing, authorized deployment identity, isolated read-only TLS source and IAP test group. Prove MFA for an allowed identity, denial for an excluded one, removal of temporary bootstrap grants, offboarding, owner recovery and three-service rollback. |
| Operations and on-call | Set maximum downtime and data loss per profile, the expected sustained workload, an alert acknowledgement target, a responder and a drill window. Time recovery to the first correct browser chart from a fresh host or isolated cloud environment. Verify old access remains blocked and record the human acknowledgement. |
| Maintainer | Reconcile findings, promote by PR, run CI, scan the staging archive, repeat candidate checks, verify drift and match the release tree to the tested digest. Publish checksums and dependency inventories only after sign-off. |

Exchange credentials through approved private channels. Record only redacted results and timing in the project.
