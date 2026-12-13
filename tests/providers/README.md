# Reporting provider contract

[check.py](check.py) runs the same queries and permission checks against two native TLS sources and the sandbox's Firestore Enterprise source. The native run starts one fresh installation per source version. The Firestore run uses an independent gateway, identity and catalog in the sandbox project and the existing synthetic source. Both modes issue two short-lived reporting keys and revoke them on exit. Never use a production workspace.

## Native sources

Use Linux with Docker Compose, Python 3.11 or later and OpenSSL. Place the [verified Linux/amd64 release archive](../../deploy/selfhost/README.md) beside its trusted `SHA256SUMS`. Run from the repository root on the checkout matching the archive version.

```bash
python3 -B tests/providers/check_test.py
python3 -B tests/providers/check.py native "$HOME/Downloads/mongo-looker-connector-linux-amd64.tar.gz"
```

The test uses the [same TLS fixture helper as the standalone lifecycle test](../selfhost_smoke.py), a fresh CA and a MongoDB user with the `read` role on the synthetic database. Its source port stays inside Docker. The installer publishes gateway and console ports on loopback. The harness stops each source and removes each disposable installation on exit. The two source versions are pinned by digest in [the local Dockerfile](../local/Dockerfile) and [the contract runner](check.py). The control database stays on the installer's pinned MongoDB 7 image.

## Firestore Enterprise

Provision the [private rehearsal pair](../../deploy/terraform/rehearsal/README.md) with the candidate image and `TF_VAR_catalog_unavailable=false`. Start with [seeded sandbox orders and shipping zones](../../deploy/sandbox/seed.py). Export `PROJECT_ID`, `OPERATOR_ACCOUNT`, `TF_VAR_region`, `TF_VAR_image_uri`, `EXPECTED_VERSION` and the image's `EXPECTED_REVISION` in the same shell.

```bash
python3 -B tests/providers/check.py firestore
```

The [rehearsal client](../../deploy/sandbox/capacity_auth.py) verifies the service's deployment, runtime identity, isolation and build before minting the operator assertion. Its read-only demo connection uses workload identity. The test only changes temporary key records and their audit history. Retain the output for the release record. Follow the [teardown instructions](../../deploy/terraform/rehearsal/README.md#teardown) after all rehearsal checks finish.

## What must pass

| Check | Expected evidence |
| --- | --- |
| Discovery and schema | Only the granted namespace appears. The orders schema has a text ID, numeric amount and date-time field. |
| Field order, date and totals | The requested fields arrive in order, dates use UTC, November 2 returns just order-002, and the two orders sum to 59. |
| Join and dimensions | The indexed match joins 42 to EU-South. The full join also yields 17 for EU-West. Filtering by region without returning it produces 42. Combining that selection with November 2 yields no rows. |
| Permission boundaries | The orders-only key cannot see the zones or resolve the join through schema, queries or filters. Neither reporting credential grants access to the owner Explain route. Both revoked keys receive 401. |
| Explain | A 50-row preview budget and positive document count for the indexed join. Require the orders amount index (`amount_1` on native MongoDB or `**/orders (amount ASC)` with a provider-specific ID on Firestore). The foreign `_id_` index alone cannot establish that the initial match used an index. Record a separate scan plan. Preserve unavailable counters as JSON `null`, distinct from measured zero and an empty index list. |
| Query limits | Unwind ordinals from one input document. Check every row at 1,000. Require HTTP 413 at 1,001 rows and at 33 stages. A write stage receives HTTP 400. |

The [gateway operator list](../../docs/query.md#pipeline-syntax) restricts every provider. Nested lookup pipelines, writes and cross-connection joins are outside it. Google documents [additional Firestore differences](https://docs.cloud.google.com/firestore/mongodb-compatibility/docs/behavior-differences), including the absence of an automatic ordered `_id` index, no retryable writes and different execution plans. Compare exact sorted results across providers and keep their Explain observations separate. This contract does not certify Atlas, sharded clusters or untested server versions.
