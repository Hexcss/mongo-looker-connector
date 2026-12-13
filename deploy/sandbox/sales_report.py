#!/usr/bin/env python3
"""Publish the November sales dataset, check it through the reporting API and print its Looker setup URL."""
import argparse
from collections import defaultdict
from decimal import Decimal
import json
import os
from pathlib import Path
from urllib.parse import parse_qs, unquote, urlsplit

from benchmark_seed import FIXTURE, ORDER_COUNT, order
from console import _gcloud
from reviewed_grants import reviewed_grants
from reference_seed import REGIONS
from report_smoke import request, sandbox_clients


DATASET = "november-sales-overview"
FIELDS = ["firstOrderAt", "region", "territory", "channel", "orders", "revenueEUR"]
DEFINITION = {
    "id": DATASET, "connectionId": "sales-lab", "database": "mlc-sandbox", "collection": "bench_orders",
    "pipeline": [
        {"$match": {"fixtureVersion": FIXTURE}},
        {"$group": {"_id": {"day": "$day", "region": "$region", "channel": "$channel"},
                    "firstOrderAt": {"$min": "$orderedAt"}, "orders": {"$sum": 1}, "cents": {"$sum": "$amountCents"}}},
        {"$lookup": {"from": {"db": "mlc-reference", "coll": "regions"},
                     "localField": "_id.region", "foreignField": "_id", "as": "territoryInfo"}},
        {"$unwind": "$territoryInfo"},
        {"$project": {"_id": {"$concat": [{"$dateToString": {"date": "$firstOrderAt", "format": "%Y%m%d"}},
                                          ":", "$_id.region", ":", "$_id.channel"]},
                      "firstOrderAt": 1, "region": "$_id.region", "territory": "$territoryInfo.territory",
                      "channel": "$_id.channel", "orders": 1, "revenueEUR": {"$divide": ["$cents", 100]}}},
        {"$sort": {"_id": 1}},
    ],
}


def expected_rows():
    buckets = defaultdict(list)
    for i in range(1, ORDER_COUNT + 1):
        sale = order(i)
        buckets[(sale["day"], sale["region"], sale["channel"])].append(sale)
    return [[min(s["orderedAt"] for s in group).strftime("%Y%m%d%H%M%S"),
             region, REGIONS[region], channel, len(group), sum(s["amountCents"] for s in group)]
            for (_, region, channel), group in sorted(buckets.items())]


def verify(host, token):
    headers = {"X-MLC-Token": token}
    namespace = {"connectionId": "@datasets", "database": "published", "collection": DATASET}
    discovery = request(host, "GET", "/api/v1/connections", headers)
    schema = request(host, "POST", "/api/v1/schema", headers, namespace)
    if discovery["connections"] != ["@datasets"] or {f["name"] for f in schema["fields"]} != set(FIELDS):
        raise RuntimeError("The reporting credential did not expose exactly the sales fields and virtual connection.")
    all_rows = expected_rows()
    filters = [[{"field": "region", "type": "TEXT", "values": ["North"]}],
               [{"field": "channel", "type": "TEXT", "values": ["web"]}]]
    filtered = [r for r in all_rows if r[1] == "North" and r[3] == "web" and r[0][:8] <= "20261115"]
    dates = {"field": "firstOrderAt", "startDate": "2026-11-01", "endDate": "2026-11-15"}
    for label, selection, expected in (("November", {}, all_rows),
                                       ("North / web / Nov 1–15", {"dimensionFilters": filters, "dateRange": dates}, filtered)):
        response = request(host, "POST", "/api/v1/query", headers, dict(namespace, fields=FIELDS, **selection))
        rows = [[*r[:-1], Decimal(str(r[-1])) * 100] for r in response["rows"]]
        if response["fields"] != FIELDS or rows != expected:
            raise RuntimeError(f"{label} did not match the independently generated fixture buckets.")
        # Looker fetches separate groups of fields for a wide chart.
        batches = []
        for batch in (FIELDS[:3], FIELDS[3:]):
            result = request(host, "POST", "/api/v1/query", headers, dict(namespace, fields=batch, chartOrder=True, **selection))
            if result["fields"] != batch:
                raise RuntimeError(f"{label} returned different batch fields.")
            batches.append(result["rows"])
        if [a + b for a, b in zip(*batches, strict=True)] != response["rows"]:
            raise RuntimeError(f"{label} field batches lost the publisher's row order.")
        print(f"{label}: {len(rows)} buckets, {sum(r[-2] for r in rows)} orders, "
              f"EUR {sum(r[-1] for r in rows) / 100:,.2f}.")
    request(host, "POST", "/api/v1/query", headers, dict(namespace, fields=["_id"]), (400, 403, 404))


def publish(key_file):
    host, _, admin = sandbox_clients()
    root = "/api/v1/admin/"
    handoff = request(host, "POST", root + "workspace/open", admin, DEFINITION, (200, 201))
    config = json.loads(parse_qs(urlsplit(handoff["url"]).query)["connectorConfig"][0])
    origin = _gcloud(os.environ["PROJECT_ID"], os.environ["OPERATOR_ACCOUNT"], "run", "services", "describe",
                     "mlc-console", "--region=" + os.getenv("TF_VAR_region", "europe-west1"), "--format=value(status.url)")
    if unquote(config["gatewayOrigin"]) != origin:
        raise RuntimeError("The sandbox returned an unexpected reporting origin.")
    reviewed = reviewed_grants([{"datasetId": DATASET, "fields": FIELDS}], lambda path: request(host, "GET", root + path, admin))
    issued = request(host, "POST", root + "tokens", admin, {
        "label": "November sales report" if key_file else "Verify November sales",
        "grants": reviewed}, 201)
    saved = False
    try:
        verify(urlsplit(origin).netloc, issued["secret"])
        if key_file:
            fd = os.open(key_file, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
            try:
                with os.fdopen(fd, "w") as private:
                    private.write(issued["secret"] + "\n")
                saved = True
            finally:
                if not saved:
                    key_file.unlink(missing_ok=True)
    finally:
        if not saved:
            request(host, "DELETE", root + "tokens/" + issued["token"]["id"], admin, expected=204)
    print(handoff["url"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--key-file", type=Path,
                        help="issue a report credential into a new private file; otherwise revoke the verification key")
    publish(parser.parse_args().key_file)
