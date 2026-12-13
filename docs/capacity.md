# Four-reader capacity check

[Run the sales fixture](sales-benchmark.md#load-the-fixture) · [Looker Studio viewer procedure](sales-benchmark.md#concurrent-filter-changes) · [Release criteria](roadmap/production.md#v016-provider-and-viewer-tests)

Use this check to measure the reporting API through the sandbox’s public HTTPS endpoint. It issues four distinct, temporary dataset keys. They share the reporting service identity. Browser rendering, Apps Script execution and independent Google viewer sessions require a separate Looker Studio test.

## Acceptance criteria

Set these targets before testing each candidate. Require exact rows in chart order, matching fields and integer-cent totals, zero unexpected errors, zero timeouts and the specified cache behavior. Keep failures in the evidence. A failed gate exits nonzero.

| Selection | Samples per connection type | Expected gateway cache | p95 target |
| --- | ---: | --- | ---: |
| First regional query per key | 16 | MISS | ≤ 5 s |
| Immediate repeat | 16 | HIT | ≤ 2 s |

The comparison uses identical November sales pipelines on the static `demo` connection and a temporary managed connection to the same Firestore Enterprise database. Both omit the separate territory lookup because the managed connection uses one endpoint. Four readers select North, Central, South and West simultaneously, then repeat their requests. Each reader rotates through all four regions. The order of the static and managed tests alternates between rounds.

The check then exercises the existing published dataset with its cross-database join. All four keys must retrieve the following values from independently calculated fixture buckets.

| Filter | Rows | Orders | Revenue |
| --- | ---: | ---: | ---: |
| November 2026 | 360 | 10,000 | €1,524,015.36 |
| North, web, November 1–15 | 15 | 408 | €62,215.17 |

After revoking the fourth key, the check replaces it with a narrower grant. The restricted schema must omit revenue. A fresh request for revenue must return HTTP 400 with `invalid_request` and no cache result while the three other readers get their exact cached rows. A request using only allowed fields must still succeed.

## Run on a deployed sandbox

Use Python 3.10+ and a signed-in sandbox operator. Verify the [published sales dataset](looker-studio.md#sandbox-sales-data-source) exists. Set `EXPECTED_REVISION` to the source revision embedded in the image. Keep the output directory outside the checkout.

```sh
set -o pipefail
export PROJECT_ID=mongo-looker-connector TF_VAR_region=europe-west1
export OPERATOR_ACCOUNT="$(gcloud config get-value account)"
export EXPECTED_VERSION=0.17.0
export EXPECTED_REVISION="$(git rev-parse HEAD)"  # when HEAD built the deployed image
WORK="$(mktemp -d)"
python3 -B deploy/sandbox/capacity.py sandbox | tee "$WORK/capacity.jsonl"
```

The client sends at most 101 requests to the reporting and admin services combined, including setup and cleanup. It creates two datasets and one managed connection with random `capacity-` names. Each key expires in ten minutes. The script revokes keys, checks for HTTP 401 and deletes the temporary datasets and connection using their original revisions, even after a failed check. If interrupted, inspect the audit trail for this run, revoke any remaining test keys and remove only the datasets and connection created by this run.

## Sustained filtering

Use the same 5 s first-read and 2 s repeat p95 targets and exact result checks above. Each run issues four ten-minute keys. All four readers change regions together every six seconds and immediately repeat the selection. Every four rounds the November end date moves back one day. Each key gets 61 distinct queries, even with unlimited cache retention. Expect 244 misses and 244 hits across six minutes. All four requests in a wave must overlap. A wrong value, wrong cache response, failed request or wave pair exceeding its time slot stops the test. The runner never queues extra traffic to catch up.

Choose the command for the deployment. Set `EXPECTED_VERSION` and `EXPECTED_REVISION` to the build being tested. The two cloud profiles require the [sales fixture](sales-benchmark.md#load-the-fixture). The private profile also requires the [private rehearsal](../deploy/terraform/rehearsal/README.md) with its pinned `TF_VAR_image_uri`. For standalone use the candidate checkout and its archive with trusted checksums.

```sh
set -o pipefail
umask 077
WORK=$(mktemp -d)
python3 -B deploy/sandbox/capacity.py sustained | tee "$WORK/public.jsonl"
python3 -B deploy/sandbox/capacity.py rehearsal-sustained | tee "$WORK/private.jsonl"
python3 -B tests/selfhost_capacity.py "$archive" | tee "$WORK/local.jsonl"
```

| Profile | Measured path |
| --- | --- |
| Public sandbox | Public HTTPS proxy and the published November sales dataset with its cross-database join |
| Private rehearsal | IAM-protected gateway and a temporary managed connection to the orders database. The regional rollup excludes the second database and territory column. |
| Standalone | Loopback reporting proxy, fresh native MongoDB TLS source, 10,000 seeded orders and a cross-database join to four regions |

For the two managed runs, require one gateway instance and 488 matching gateway log entries, each showing an active pool and completed handshakes. Allow at most eight new connections between the first and last observed counters. This allows two waves of four readers for warm-up and reconnection. It excludes connections created before the first sample. The standalone runner checks this automatically. Run `capacity_resources.py` on the private JSONL to complete the cloud check. The public sustained workload measures a static source.

Wait for `finish` with `passed: true` and exit code zero. Teardown verifies key revocation. Keep evidence private. Use the resource summary below for the two cloud runs. These are paced API checks. Use [the viewer procedure](sales-benchmark.md#concurrent-filter-changes) for browser render times and separate Google identities.

## Optional isolated burst

Use the [private rehearsal stack](../deploy/terraform/rehearsal/README.md) with its normal catalog, the same version and revision, and `TF_VAR_image_uri` set to the candidate image by digest. Run once before destroying that stack.

```sh
python3 -B deploy/sandbox/capacity.py rehearsal | tee "$WORK/burst.jsonl"
```

The script verifies the rehearsal service name, identity, configuration, digest, sole traffic revision, denial of anonymous requests, one-instance ceiling and four request slots. It refuses to run this profile against the public service. The resource budget is one burst of 12 simultaneous requests to the two-order fixture, with at most 20 gateway requests including setup, recovery and cleanup. Terraform configures 1 vCPU, 512 MiB and a 60-second gateway timeout. Timed requests have a 30-second socket timeout and no retries.

At least one request must return the exact two orders. Only HTTP 429 rejections are acceptable alongside successful responses. After the burst, readiness and a fresh exact read must together finish within five seconds. Record actual response counts and durations. If all requests succeed, the service handled the burst and the rejection threshold remains unknown.

## Read the evidence

Each JSON line records a UTC event. Wave samples include elapsed milliseconds, dispatch spread, HTTP status, outcome, cache header and a validated request ID for matching [gateway pool metrics](diagnostics.md#source-connections-under-load). The timer starts at simultaneous client dispatch and includes DNS, fresh TLS and transfer through the last response byte. A first selection indicates a result-cache miss, without asserting a service cold start. The median uses the middle pair and p95 uses nearest rank, so p95 is the slowest of 16 samples.

Use the same UTC window and revision when reporting Cloud Monitoring CPU, memory and instance counts. Retain the sample sizes, errors, rejections, cache counts and final pass state with the results. This workload establishes a measured operating point only for the tested fixture, deployment and concurrency.

## Summarize gateway resource usage

Allow three minutes after the last request for metrics to arrive. With the same sandbox environment and read access to Logging and Monitoring, run the summary against each saved file.

```sh
python3 -B deploy/sandbox/capacity_resources.py "$WORK/capacity.jsonl"
python3 -B deploy/sandbox/capacity_resources.py "$WORK/burst.jsonl"
```

The first output line covers gateway logs for the exact 64 comparison requests, 488 sustained reads or the burst requests that reached the gateway. A Cloud Run 429 can precede application logging. The command rejects missing or duplicate matches and mixed revisions. It reports distinct Cloud Run instances as a proxy for gateway process count and omits the instance IDs.

- `created_delta` sums each instance’s last observed creation count minus its first. Activity before the first matching request, including the initial connection, falls outside that delta.
- `open_last_sum` adds the last observed open counts per instance. Those observations can occur at different times.
- `peak_per_instance` is the highest process-lifetime peak reported by a sampled instance. It may predate the run.

CPU and memory use [Cloud Run utilization distributions](https://cloud.google.com/monitoring/api/metrics_gcp_p_z#run) for the observed gateway revision. Each line shows the observed minute count and largest one-minute mean percentage, weighted by observation count within each interval. Include every interval that overlaps the full run from setup through cleanup. Both telemetry sources can include other work on the same deployment. These values cannot isolate individual requests or compare CPU between interleaved connection types.

To replay without network access, add `--offline capture.json`. Provide a local JSON object containing `logs` (the matching gateway LogEntry array) and `cpu` and `memory` (the corresponding raw Monitoring timeSeries list responses). Keep raw captures private. A missing metric or incomplete log set fails the check. Wait for ingestion and rerun the summary against the original file.
