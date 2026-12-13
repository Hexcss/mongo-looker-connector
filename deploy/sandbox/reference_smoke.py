#!/usr/bin/env python3
"""Verify the workload against two distinct Firestore MongoDB endpoints."""
import json
import secrets
from collections import defaultdict
from contextlib import ExitStack

from benchmark_seed import order, ORDER_COUNT
from report_smoke import request, sandbox_clients
from reviewed_grants import reviewed_grants


def verify_sparse_chart(host, headers, namespace):
    # Looker's schema sample sees the populated rows first. Its chart query sees
    # 100 null rows before the first populated amount and boolean.
    selected = {"$match": {"_id": {"$gte": order(1)["_id"], "$lte": order(110)["_id"]}}}
    populated = {"$gt": ["$_id", order(100)["_id"]]}
    projection = {"$project": {"_id": 0, "amount": {"$cond": [populated, "$amountCents", None]},
                               "active": {"$cond": [populated, True, None]}}}
    def pipeline(direction):
        return [selected, {"$sort": {"_id": direction}}, projection]
    schema = request(host, "POST", "/api/v1/schema", headers, dict(namespace, pipeline=pipeline(-1)))["fields"]
    assert {f["name"]: f["type"] for f in schema} == {"amount": "NUMBER", "active": "BOOLEAN"}
    query = dict(namespace, pipeline=pipeline(1), fields=["amount", "active"],
                 dateRange={"field": "orderedAt", "startDate": "2026-11-01", "endDate": "2026-11-30"})
    rows = request(host, "POST", "/api/v1/query", headers, query)["rows"]
    assert rows[:100] == [[None, None]] * 100
    assert len(rows) == 110 and all(row[0] == order(i)["amountCents"] and row[1] is True
                                    for i, row in enumerate(rows[100:], 101))
    print("Verified numeric and boolean chart values following 100 null rows in a dated read.")


def verify():
    host, transport, admin = sandbox_clients()
    base = {"connectionId": "sales-lab", "database": "mlc-sandbox", "collection": "bench_orders"}
    target = dict(base, database="mlc-reference", collection="regions")
    stages = [
        {"$match": {"fixtureVersion": "sales-v1", "channel": "web"}},
        {"$group": {"_id": "$region", "cents": {"$sum": "$amountCents"}}},
        {"$lookup": {"from": {"db": target["database"], "coll": target["collection"]},
                     "localField": "_id", "foreignField": "_id", "as": "region"}},
        {"$unwind": "$region"},
        {"$project": {"_id": 0, "region": "$region._id", "cents": 1, "territory": "$region.territory"}},
        {"$sort": {"region": 1}},
    ]
    totals = defaultdict(int)
    names = {"North": "Northern territory", "West": "Western territory", "South": "Southern territory", "Central": "Central territory"}
    for i in range(1, ORDER_COUNT + 1):
        row = order(i)
        if row["channel"] == "web":
            totals[row["region"]] += row["amountCents"]
    fields = ["cents", "region", "territory"]
    expected = [[total, region, names[region]] for region, total in sorted(totals.items())]
    name = "reference-check-" + secrets.token_hex(5)

    def workspace(path, body):
        return request(host, "POST", "/api/v1/admin/workspace/" + path, admin, body)
    body = dict(base, pipeline=stages)
    preview = workspace("preview", body)
    assert [f["name"] for f in preview["fields"]] == fields and preview["rows"] == expected
    stats = workspace("explain", body)
    assert stats["rowLimit"] == 50 and stats["documentsExamined"] >= len(expected), stats
    with ExitStack() as cleanup:
        def issue(grants):
            reviewed = reviewed_grants(grants, lambda path: request(host, "GET", "/api/v1/admin/" + path, admin))
            response = request(host, "POST", "/api/v1/admin/tokens", admin, {"label": name, "grants": reviewed}, 201)
            cleanup.callback(request, host, "DELETE", "/api/v1/admin/tokens/" + response["token"]["id"], admin, None, 204)
            return {**transport, "X-MLC-Token": response["secret"]}

        both, partial = issue([base, target]), issue([base])
        verify_sparse_chart(host, partial, base)
        assert request(host, "POST", "/api/v1/query", both, dict(body, fields=fields))["rows"] == expected
        request(host, "POST", "/api/v1/query", partial, dict(body, fields=fields), (403, 404))
        request(host, "POST", "/api/v1/schema", partial, body, (403, 404))
        published = request(host, "POST", "/api/v1/admin/datasets", admin, dict(body, id=name, fields=preview["fields"]), 201)
        cleanup.callback(request, host, "DELETE", "/api/v1/admin/datasets/" + name, admin, {"revision": published["revision"]}, 204)
        reader = issue([{"datasetId": name, "fields": fields}])
        query = {"connectionId": "@datasets", "database": "published", "collection": name, "fields": fields,
                 "filters": {"region": "North"}}
        for cache in ("MISS", "HIT"):
            assert request(host, "POST", "/api/v1/query", reader, query, cache=cache)["rows"] == [r for r in expected if r[1] == "North"]
    print("Verified four regional totals over two physical databases, partial-grant denials and filtered cache isolation.", json.dumps(stats))


if __name__ == "__main__":
    verify()
