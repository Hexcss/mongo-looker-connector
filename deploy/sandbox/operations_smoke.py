#!/usr/bin/env python3
"""Check logging, notification delivery and the scheduled probe using saved rehearsal output."""
import argparse
import base64
from datetime import datetime
import json
import os
from pathlib import Path
import re
import subprocess
import time


PROJECT = "mongo-looker-connector"
DRILL = "mlc-rehearsal-gateway"
ROUTES = {"catalog": "GET /ready", "source": "POST /api/v1/admin/connections/{id}/test"}


class CheckFailed(Exception):
    """Only raise with fixed labels, never log bodies or messages."""


def probes(lines):
    ids = {}
    for line in lines:
        match = re.fullmatch(r"(catalog|source)_(unavailable|ready) HTTP (503|200), request ([0-9a-f]{32})", line.strip())
        if not match:
            continue
        name, result, status, rid = match.groups()
        if result == "unavailable" and status == "503":
            ids[name + "_unavailable"] = rid
            ids.pop(name + "_ready", None)
        elif result == "ready" and status == "200" and name + "_unavailable" in ids:
            ids[name + "_ready"] = rid
    if len(set(ids.values())) != 4:
        raise CheckFailed("Provide the outage and recover logs in order with four distinct request IDs.")
    return ids


def timestamp(text):
    return datetime.fromisoformat(text.replace("Z", "+00:00")).timestamp()


def correlate(rows, ids):
    """Only a successful check of the same dependency after its 503 proves recovery."""
    by_id = {row["jsonPayload"]["request_id"]: row for row in rows}
    failures = {}
    for name, route in ROUTES.items():
        error = name + "_unavailable"
        failed, recovered = by_id.get(ids[error]), by_id.get(ids[name + "_ready"])
        if not failed or not recovered:
            continue
        bad, good = failed["jsonPayload"], recovered["jsonPayload"]
        if (bad.get("route") == good.get("route") == route and bad.get("status") == 503
                and bad.get("error_code") == error and good.get("status") == 200 and not good.get("error_code")
                and timestamp(failed["timestamp"]) < timestamp(recovered["timestamp"])):
            failures[name] = timestamp(failed["timestamp"])
    return failures


def notifications(messages, failures):
    matched = set()
    for item in messages:
        # gcloud can render Pub/Sub data as decoded JSON or a base64 string.
        try:
            data = item["message"]["data"]
            if isinstance(data, str):
                data = json.loads(data if data.lstrip().startswith("{") else base64.b64decode(data, altchars=b"-_", validate=True))
            incident = data["incident"]
            labels = (incident.get("resource") or {}).get("labels") or {}
            if incident["state"] != "open" or labels.get("service_name", DRILL) != DRILL:
                continue
            # A second failure can notify the same open incident. Pub/Sub
            # keeps the original publication time even on redelivery.
            message = item["message"]
            published = timestamp(message["publishTime"]) if "publishTime" in message else int(incident["started_at"])
            for name, failed_at in failures.items():
                if (incident["policy_name"] == "mlc-sandbox / " + name
                        and -5 <= published - failed_at <= 900):
                    matched.add(name)
        except (ValueError, KeyError, TypeError, AttributeError):
            continue  # Ignore unrelated notifications without printing their content.
    return matched


def scheduler_ok(cloud, region):
    job = cloud("scheduler", "jobs", "describe", "mlc-sandbox-readiness", "--location=" + region,
                "--format=json(state,status.code,lastAttemptTime,httpTarget.httpMethod,httpTarget.uri)")
    target = job.get("httpTarget", {})
    if (job.get("state") != "ENABLED" or not job.get("lastAttemptTime") or (job.get("status") or {}).get("code", 0) not in (0, "0")
            or target.get("httpMethod") != "GET"
            or not re.fullmatch(r"https://mlc-sandbox-[a-z0-9.-]+\.run\.app/ready", target.get("uri", ""))):
        return False
    attempted = timestamp(job["lastAttemptTime"])
    if not -5 <= time.time() - attempted <= 600:
        return False
    query = (f'resource.type="cloud_run_revision" AND resource.labels.location="{region}" '
             'AND resource.labels.service_name="mlc-sandbox" AND httpRequest.requestMethod="GET" '
             f'AND httpRequest.requestUrl="{target["uri"]}" AND httpRequest.status=200 '
             'AND httpRequest.userAgent:"Google-Cloud-Scheduler"')
    rows = cloud("logging", "read", query, "--freshness=11m", "--limit=5", "--format=json(timestamp)")
    return any(-5 <= timestamp(row["timestamp"]) - attempted <= 45 for row in rows)


def verify(cloud, region, ids, timeout):
    request_ids = " OR ".join(f'jsonPayload.request_id="{rid}"' for rid in ids.values())
    query = (f'resource.type="cloud_run_revision" AND resource.labels.location="{region}" '
             f'AND resource.labels.service_name="{DRILL}" AND jsonPayload.message="HTTP request" '
             f'AND jsonPayload.service="gateway" AND ({request_ids})')
    deadline = time.monotonic() + timeout
    failures, delivered, scheduled = {}, set(), False
    while True:
        if len(failures) < 2:
            rows = cloud("logging", "read", query, "--freshness=6h", "--limit=16",
                         "--format=json(timestamp,jsonPayload.request_id,jsonPayload.route,jsonPayload.status,jsonPayload.error_code)")
            failures = correlate(rows, ids)
            if len(failures) == 2:
                print("Verified four Cloud Logging request IDs, dependency errors and subsequent recovery.", flush=True)
        if len(failures) == 2 and len(delivered) < 2:
            messages = cloud("pubsub", "subscriptions", "pull", "mlc-sandbox-incidents", "--no-auto-ack",
                             "--limit=50", "--format=json(message.data,message.publishTime)")
            for name in sorted(notifications(messages, failures) - delivered):
                delivered.add(name)
                print(f"Verified a fresh {name} policy notification without acknowledging it.", flush=True)
        if not scheduled:
            scheduled = scheduler_ok(cloud, region)
            if scheduled:
                print("Verified the scheduled readiness request returned HTTP 200.", flush=True)
        if len(delivered) == 2 and scheduled:
            return
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            missing = [n + " logs" for n in ROUTES if n not in failures]
            missing += [n + " notification" for n in ROUTES if n not in delivered]
            if not scheduled:
                missing.append("scheduled readiness")
            raise CheckFailed("Timed out waiting for " + ", ".join(missing) + ".")
        time.sleep(min(15, remaining))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("logs", nargs="+", type=Path, help="rehearsal.py outage then recover output, in order")
    parser.add_argument("--timeout", type=int, default=720, help="polling timeout in seconds")
    args = parser.parse_args()
    region = os.getenv("TF_VAR_region", "europe-west1")
    if os.getenv("PROJECT_ID") != PROJECT or not re.fullmatch("[a-z]+-[a-z]+[0-9]+", region):
        parser.error("Use the configured sandbox project and region.")

    def cloud(*command):
        # Capture both output streams. Neither raw logs nor notification payloads
        # belong in terminal output, including when a gcloud invocation fails.
        result = subprocess.run(["gcloud", *command, "--account=" + os.environ["OPERATOR_ACCOUNT"],
                                 "--project=" + PROJECT, "--quiet"], capture_output=True, timeout=60, check=True)
        return json.loads(result.stdout)

    try:
        verify(cloud, region, probes(line for path in args.logs for line in path.read_text().splitlines()), args.timeout)
    except CheckFailed as err:
        parser.exit(1, str(err) + "\n")
    except (OSError, KeyError, ValueError, TypeError, AttributeError, subprocess.SubprocessError):
        parser.exit(1, "Unable to verify evidence. Check local files and Cloud Logging, Scheduler and Pub/Sub permissions.\n")


if __name__ == "__main__":
    main()
