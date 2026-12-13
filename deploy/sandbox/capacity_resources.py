#!/usr/bin/env python3
"""Summarize gateway resource use during one capacity.py run, live or offline."""
import argparse
from collections import Counter, defaultdict
from datetime import datetime, timedelta, timezone
import http.client
import json
import math
import os
from pathlib import Path
import re
import subprocess
from urllib.parse import urlencode

from capacity import INTERVAL, QUERY, ROUNDS
from console import _gcloud

# Two full waves of four readers allow warm-up and reconnections after the
# first measured request, while ruling out a fresh connection per cache miss.
MAX_MANAGED_CREATED_DELTA = 8


class EvidenceError(ValueError):
    """Only operator-facing messages, without raw request or response data."""


def check(ok, message):
    if not ok:
        raise EvidenceError(message)


def utc(value):
    # Cloud Logging may include nanoseconds, Python 3.10 accepts microseconds.
    value = re.sub(r"(\.\d{6})\d+", r"\1", value)
    dt = datetime.fromisoformat(value.replace("Z", "+00:00"))
    check(dt.tzinfo, "Timestamps must include their offset.")
    return dt.astimezone(timezone.utc)


def workload(events):
    first, last = events[0], events[-1]
    check(first["event"] == "start" and last["event"] == "finish", "Incomplete evidence.")
    start, end = utc(first["utc"]), utc(last["utc"])
    check(start < end <= start + timedelta(minutes=15), "Unexpected test duration.")
    rehearsal = first["profile"] in ("rehearsal", "rehearsal-sustained")
    sustained = first["profile"] in ("sustained", "rehearsal-sustained")
    check(rehearsal or sustained or first["profile"] == "sandbox", "Unexpected service.")
    wanted = {"static": 32, "managed": 32}
    if rehearsal:
        wanted = {"rehearsal": 13}
    if sustained:
        check(end - start >= timedelta(seconds=(ROUNDS - 1) * INTERVAL), "Truncated sustained workload.")
        wanted = {"sustained": ROUNDS * 8}
    ids = {}
    managed_samples = []
    counts = Counter()
    for wave in events:
        if wave["event"] != "wave" or wave["profile"] not in wanted:
            continue
        if sustained:
            i = counts["sustained"] // 4
            check(wave["wave"] == i // 2 + 1 and wave["phase"] == ("repeat" if i % 2 else "first")
                  and len(wave["samples"]) == 4 and wave["overlap_ms"] > 0, "Invalid sustained wave.")
            if rehearsal:
                managed_samples.extend(wave["samples"])
        for sample in wave["samples"]:
            counts[wave["profile"]] += 1
            if rehearsal and not sustained and sample["status"] == 429:
                continue  # Cloud Run may reject before reaching the gateway.
            rid = sample["request_id"]
            check(re.fullmatch("[a-f0-9]{32}", rid or "") and rid not in ids, "Missing or duplicate sample ID.")
            ids[rid] = sample["status"]
    check(counts == wanted and ids, "Expected a complete set of workload samples.")
    run = dict(start=start, end=end, ids=ids, service="mlc-rehearsal-gateway" if rehearsal else "mlc-sandbox")
    if rehearsal and sustained:
        check(last.get("passed") is True, "Managed sustained workload did not pass.")
        run["managed_samples"] = managed_samples
    return run


def managed_reuse(samples, payloads):
    """Correlate paired waves with one isolated gateway's chronological logs."""
    expected = {}
    for i, sample in enumerate(samples):
        rid = sample["request_id"]
        cache = "MISS" if i % 8 < 4 else "HIT"
        check(re.fullmatch("[a-f0-9]{32}", rid or "") and rid not in expected and sample["status"] == 200
              and sample.get("outcome") == "ok" and sample.get("cache") == cache, "Invalid managed sample.")
        expected[rid] = cache
    check(len(expected) == ROUNDS * 8, "Incomplete managed workload.")
    seen = set()
    values = []
    for payload in payloads:
        rid = payload.get("request_id")
        if rid not in expected:
            continue  # Standalone logs include setup and readiness checks.
        check(rid not in seen and payload.get("service") == "gateway" and payload.get("route") == "POST " + QUERY
              and payload.get("status") == 200 and payload.get("cache") == expected[rid],
              "Managed gateway logs differ from the captured samples.")
        seen.add(rid)
        raw = payload.get("source_pools", {}).get("managed", {})
        pool = {}
        for key in ("created", "ready", "open", "peak"):
            n = raw.get(key)
            check(type(n) is int or (type(n) is float and n.is_integer()), "Invalid managed counter.")
            pool[key] = int(n)
        check(0 < pool["ready"] <= pool["created"] and 0 < pool["open"] <= pool["peak"] <= pool["created"],
              "Expected an active managed pool with completed connections.")
        values.append(pool)
    check(seen == expected.keys(), "Missing managed gateway samples.")
    check(all(a[k] <= b[k] for a, b in zip(values, values[1:]) for k in ("created", "ready", "peak")),
          "Managed counters reset or logs are out of sequence.")
    growth = values[-1]["created"] - values[0]["created"]
    check(growth <= MAX_MANAGED_CREATED_DELTA,
          f"Managed pool created {growth} additional connections. Maximum is {MAX_MANAGED_CREATED_DELTA}.")
    return dict(created_delta=growth, created_delta_limit=MAX_MANAGED_CREATED_DELTA, ready_last=values[-1]["ready"],
                open_last_sum=values[-1]["open"], peak_per_instance=values[-1]["peak"], samples=len(values))


def pools(run, logs, region):
    instances = defaultdict(list)
    revisions = set()
    seen = set()
    for log in logs:
        labels, payload = log["resource"]["labels"], log["jsonPayload"]
        rid, instance = payload["request_id"], log["labels"]["instanceId"]
        check(instance and labels["service_name"] == run["service"] and labels["location"] == region
              and rid in run["ids"] and rid not in seen and run["ids"][rid] == payload["status"],
              "Gateway logs differ from the captured samples.")
        revisions.add(labels["revision_name"])
        seen.add(rid)
        instances[instance].append((utc(log["timestamp"]), payload))
    check(seen == run["ids"].keys(), "Missing gateway samples. Allow time for log ingestion.")
    check(len(revisions) == 1, "The run spans multiple revisions.")
    revision = revisions.pop()
    check(re.fullmatch(run["service"] + "-[a-z0-9-]+", revision), "Unexpected revision.")
    result = dict(revision=revision, instances=len(instances), samples=len(seen))
    for entries in instances.values():
        entries.sort(key=lambda x: x[0])
    for name in ("static", "managed"):
        if name == "managed" and "managed_samples" in run:
            check(len(instances) == 1, "Managed reuse requires exactly one gateway instance.")
            entries, = instances.values()
            result[name] = managed_reuse(run["managed_samples"], (payload for _, payload in entries))
            continue
        created, opened, peak = 0, 0, 0
        for entries in instances.values():
            values = [payload["source_pools"][name] for _, payload in entries]
            check(all(a["created"] <= b["created"] for a, b in zip(values, values[1:])),
                  "Counters reset or logs are out of sequence.")
            created += values[-1]["created"] - values[0]["created"]
            opened += values[-1]["open"]
            peak = max(peak, *(v["peak"] for v in values))
        result[name] = dict(created_delta=created, open_last_sum=opened, peak_per_instance=peak)
    return result


def usage(run, metrics):
    weight, total = Counter(), Counter()
    check(not metrics.get("nextPageToken"), "Incomplete Monitoring response.")
    for series in metrics.get("timeSeries", []):
        for point in series["points"]:
            interval = point["interval"]
            start, end = utc(interval["startTime"]), utc(interval["endTime"])
            if end <= run["start"] or start >= run["end"]:
                continue
            distribution = point["value"]["distributionValue"]
            n = int(distribution["count"])
            if n > 0:
                mean = float(distribution.get("mean", 0))
                check(math.isfinite(mean) and mean >= 0, "Invalid distribution.")
                weight[end] += n
                total[end] += n * mean
    check(weight, "No overlapping Monitoring data yet. Retry after ingestion.")
    return dict(minutes=len(weight), peak_mean_percent=round(100 * max(total[t] / weight[t] for t in weight), 3))


def log_rows(run, project, account, region):
    rows = []
    ids = list(run["ids"])
    for offset in range(0, len(ids), 80):
        rows.extend(log_batch(run, project, account, region, ids[offset:offset+80]))
    return rows


def log_batch(run, project, account, region, batch):
    ids = " OR ".join(f'"{rid}"' for rid in batch)
    query = (f'resource.type="cloud_run_revision" AND resource.labels.service_name="{run["service"]}" '
             f'AND resource.labels.location="{region}" AND jsonPayload.service="gateway" '
             f'AND jsonPayload.request_id=({ids}) '
             f'AND timestamp>="{(run["start"] - timedelta(minutes=1)).isoformat()}" '
             f'AND timestamp<="{(run["end"] + timedelta(minutes=1)).isoformat()}"')
    return json.loads(_gcloud(project, account, "logging", "read", query, "--limit=100", "--format=json"))


def monitoring(run, project, region, revision, token, resource):
    query = urlencode({
        "filter": (f'metric.type="run.googleapis.com/container/{resource}/utilizations" '
                   f'AND resource.type="cloud_run_revision" AND resource.labels.service_name="{run["service"]}" '
                   f'AND resource.labels.location="{region}" AND resource.labels.revision_name="{revision}"'),
        "interval.startTime": (run["start"] - timedelta(minutes=1)).isoformat(),
        "interval.endTime": (run["end"] + timedelta(minutes=1)).isoformat(),
    })
    conn = http.client.HTTPSConnection("monitoring.googleapis.com", timeout=30)
    try:
        conn.request("GET", f"/v3/projects/{project}/timeSeries?{query}", headers={"Authorization": "Bearer " + token})
        response = conn.getresponse()
        check(response.status == 200, f"Monitoring returned HTTP {response.status}.")
        return json.loads(response.read(2 * 1024 * 1024))
    finally:
        conn.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("evidence", type=Path)
    parser.add_argument("--offline", type=Path, help="Local JSON object containing logs, cpu and memory")
    args = parser.parse_args()
    try:
        run = workload([json.loads(line) for line in args.evidence.read_text().splitlines()])
        region = os.getenv("TF_VAR_region", "europe-west1")
        check(re.fullmatch("[a-z]+-[a-z]+[0-9]+", region), "Invalid region.")
        if args.offline:
            saved = json.loads(args.offline.read_text())
            logs = saved["logs"]
        else:
            project, account = os.environ["PROJECT_ID"], os.environ["OPERATOR_ACCOUNT"]
            check(project == "mongo-looker-connector", "Use the synthetic sandbox.")
            logs = log_rows(run, project, account, region)
            token = _gcloud(project, account, "auth", "print-access-token")
        result = pools(run, logs, region)
        result.update(service=run["service"], start=run["start"].isoformat(), end=run["end"].isoformat())
        print(json.dumps({"gateway": result}), flush=True)
        for resource in ("cpu", "memory"):
            data = saved[resource] if args.offline else monitoring(run, project, region, result["revision"], token, resource)
            print(json.dumps({resource: usage(run, data)}))
    except EvidenceError as exc:
        parser.exit(1, f"Resource check failed. {exc}\n")
    except (OSError, KeyError, TypeError, IndexError, ValueError, http.client.HTTPException, subprocess.SubprocessError) as exc:
        parser.exit(1, f"Resource check failed ({type(exc).__name__}). Check input, permissions and ingestion lag.\n")


if __name__ == "__main__":
    main()
