#!/usr/bin/env python3
"""Verify that a rejected reporting request can be traced through both services."""
import http.client
import json
import os
import re
import secrets
import time

from console import _gcloud


def main():
    project = os.environ["PROJECT_ID"]
    account = os.environ["OPERATOR_ACCOUNT"]
    region = os.environ.get("TF_VAR_region", "europe-west1")
    origin = _gcloud(project, account, "run", "services", "describe", "mlc-console",
                     f"--region={region}", "--format=value(status.url)")
    if not re.fullmatch(r"https://[a-z0-9.-]+\.run\.app", origin):
        raise SystemExit("Unable to resolve the sandbox hosted service.")

    # This never-issued credential has the public reporting token format. The
    # hosted transport forwards it and the gateway rejects it before any query.
    dummy = "mlc_" + secrets.token_hex(16) + "." + secrets.token_urlsafe(32)
    conn = http.client.HTTPSConnection(origin.removeprefix("https://"), timeout=30)
    try:
        conn.request("GET", "/api/v1/connections", headers={"Authorization": "Bearer " + dummy})
        response = conn.getresponse()
        request_id = response.getheader("X-Request-ID", "")
        if response.status != 401 or not re.fullmatch(r"[a-f0-9]{32}", request_id):
            raise SystemExit("Expected a denied report with a generated request ID.")
        error = json.loads(response.read(4096)).get("error", {})
        if error.get("code") != "unauthorized" or error.get("requestId") != request_id:
            raise SystemExit("The public error body and header must have the same request ID.")
    finally:
        conn.close()
    query = (f'resource.type="cloud_run_revision" AND jsonPayload.request_id="{request_id}" '
             'AND jsonPayload.status=401 AND jsonPayload.duration_ms>=0')
    deadline = time.monotonic() + 120
    while True:
        rows = _gcloud(project, account, "logging", "read", query, "--freshness=10m",
                       "--limit=10", "--format=value(jsonPayload.service,jsonPayload.route)")
        if set(rows.splitlines()) >= {"gateway\tGET /api/v1/connections", "console\t/api/v1/connections"}:
            print(f"Verified the console and gateway reported the denied request {request_id} in Cloud Logging.")
            return
        if time.monotonic() >= deadline:
            raise SystemExit(f"Both log entries for request {request_id} were not visible within two minutes.")
        time.sleep(5)


if __name__ == "__main__":
    main()
