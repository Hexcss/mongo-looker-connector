#!/usr/bin/env python3
"""Run the same reporting contract against the synthetic orders and shipping zones."""
import argparse
from contextlib import ExitStack
from datetime import datetime, timedelta, timezone
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
from urllib.parse import urlencode


ROOT = Path(__file__).resolve().parents[2]
SANDBOX = ROOT / "deploy/sandbox"
sys.path.insert(0, str(ROOT / "tests"))
sys.path.insert(0, str(SANDBOX))
import selfhost_smoke as local
from rehearsal import DrillError
from reviewed_grants import reviewed_grants

MONGO_8 = "mongo:8.0@sha256:a41c17abd625b1417858c7c316906cf295f219a8d2fa19340b96be04b3233908"


def expect(actual, expected, label):
    # JSON comparison preserves the distinction between false and numeric 0.
    if json.dumps(actual, sort_keys=True) != json.dumps(expected, sort_keys=True):
        # Keep credentials, unexpected fields and response data out of CI logs.
        raise RuntimeError(f"{label} failed")


def record_plan(case, plan):
    expect(plan["rowLimit"], 50, "Explain row limit")
    stats = {"case": case, "rowLimit": plan["rowLimit"]}
    for name in ("documentsExamined", "keysExamined"):
        value = plan[name]
        if value is not None and (type(value) is not int or value < 0):
            raise RuntimeError(f"Invalid Explain counter {name}")
        stats[name] = value
    indexes = plan["indexesUsed"]
    if indexes is not None and (not isinstance(indexes, list) or not all(isinstance(s, str) and s for s in indexes)):
        raise RuntimeError("Invalid Explain index list")
    if case == "indexed_join":
        # Firestore appends an installation-specific ID to the index descriptor.
        # A foreign _id_ lookup alone says nothing about the initial orders match.
        if not any(name == "amount_1" or name.partition("@")[0] in ("**/orders (amount ASC)", "orders (amount ASC)")
                   for name in indexes or ()) or not stats["documentsExamined"]:
            raise RuntimeError("Missing orders amount index or document count for the indexed join")
    stats["indexesUsed"] = indexes
    print(json.dumps(stats), flush=True)


def check_reporting(api, admin, database):
    """The owner only issues credentials, runs Explain and revokes credentials."""
    order = {"connectionId": "demo", "database": database, "collection": "orders"}
    zone = dict(order, collection="shipping_zones")
    path = "/api/v1/"
    expires = (datetime.now(timezone.utc) + timedelta(minutes=10)).isoformat()

    with ExitStack() as cleanup:
        def issue(*grants):
            reviewed = reviewed_grants(list(grants), lambda path: admin("GET", path, None, 200))
            created = admin("POST", "tokens", {
                "label": "provider-" + secrets.token_hex(8), "grants": reviewed, "expiresAt": expires
            }, 201)
            cleanup.callback(admin, "DELETE", "tokens/" + created["token"]["id"], {}, 204)
            return created["secret"]

        both = issue(order, zone)
        restricted = issue(order)

        def get(endpoint, secret=both, status=200):
            return api(secret, "GET", path + endpoint, None, status)

        def post(body, endpoint="query", secret=both, status=200):
            return api(secret, "POST", path + endpoint, body, status)

        expect(get("connections"), {"connections": ["demo"]}, "Connection discovery")
        expect(get("connections/demo/databases"), {"databases": [database]}, "Database discovery")
        names = "collections?" + urlencode({"connectionId": "demo", "database": database})
        expect(get(names), {"collections": ["orders", "shipping_zones"]}, "Collection discovery")
        expect(get(names, restricted), {"collections": ["orders"]}, "Restricted discovery")
        expect(post(order, "schema"), {"fields": [
            {"name": "_id", "type": "TEXT"}, {"name": "amount", "type": "NUMBER"},
            {"name": "orderedAt", "type": "YEAR_MONTH_DAY_SECOND"}
        ]}, "Source type inference")
        columns = ["orderedAt", "amount", "_id"]
        sorted_orders = dict(order, fields=columns, pipeline=[{"$sort": {"_id": 1}}])
        rows = [["20261101120000", 42, "order-001"], ["20261102153000", 17, "order-002"]]
        expect(post(sorted_orders), {"fields": columns, "rows": rows}, "Requested field order")
        date = dict(field="orderedAt", startDate="2026-11-02", endDate="2026-11-02")
        expect(post(dict(sorted_orders, dateRange=date)), {"fields": columns, "rows": rows[1:]}, "UTC date filter")
        totals = dict(order, fields=["orders", "amount"], pipeline=[
            {"$group": {"_id": None, "orders": {"$sum": 1}, "amount": {"$sum": "$amount"}}}
        ])
        expect(post(totals), {"fields": totals["fields"], "rows": [[2, 59]]}, "Aggregate count and total")
        join = [{"$lookup": {"from": "shipping_zones", "localField": "_id", "foreignField": "_id", "as": "zone"}},
                {"$unwind": "$zone"}, {"$project": {"_id": 0, "region": "$zone.region", "amount": 1}},
                {"$sort": {"amount": -1}}]
        joined = dict(order, pipeline=join)
        expect(post(joined, "schema"), {"fields": [{"name": "amount", "type": "NUMBER"},
                                                    {"name": "region", "type": "TEXT"}]}, "Joined schema")
        query = dict(joined, fields=["region", "amount"])
        expect(post(query), {"fields": query["fields"], "rows": [["EU-South", 42], ["EU-West", 17]]}, "Joined rows")
        selected = dict(query, fields=["amount"], dimensionFilters=[
            [{"field": "region", "type": "TEXT", "values": ["EU-South", "EU-East"]}]
        ])
        expect(post(selected), {"fields": ["amount"], "rows": [[42]]}, "Region filter")
        expect(post(dict(selected, dateRange=date)), {"fields": ["amount"], "rows": []}, "Combined filters")
        post(joined, "schema", restricted, 404)
        post(query, secret=restricted, status=404)
        post(selected, secret=restricted, status=404)
        post(dict(zone, fields=["region"]), secret=restricted, status=404)
        indexed = dict(order, pipeline=[{"$match": {"amount": 42}}, *join[:3]])
        expect(post(dict(indexed, fields=query["fields"])), {"fields": query["fields"], "rows": [["EU-South", 42]]},
               "Indexed match and joined region")
        for secret in (both, restricted):
            post(indexed, "admin/workspace/explain", secret, 403)
        record_plan("indexed_join", admin("POST", "workspace/explain", indexed, 200))
        record_plan("scan", admin("POST", "workspace/explain", dict(order, pipeline=[]), 200))

        # Build bounded output from one fixture order. The extra row must fail
        # the whole report instead of silently returning a truncated page.
        expand = [{"$limit": 1}, {"$project": {"_id": 0, "ordinal": list(range(1001))}},
                  {"$unwind": "$ordinal"}, {"$sort": {"ordinal": 1}}]
        bounded = dict(order, fields=["ordinal"], pipeline=expand + [{"$limit": 1000}])
        expect(post(bounded), {"fields": ["ordinal"], "rows": [[i] for i in range(1000)]}, "1,000-row result")
        post(dict(bounded, pipeline=expand), status=413)
        post(dict(sorted_orders, pipeline=[{"$limit": 1}] * 33), status=413)
        post(dict(sorted_orders, pipeline=[{"$out": "forbidden"}]), status=400)

    for secret in (both, restricted):
        get("connections", secret, 401)
    print("PASS discovery, types, field order, filters, joins, Explain, result and stage limits, revocation.", flush=True)


def native(archive):
    for image in (local.MONGO, MONGO_8):
        with tempfile.TemporaryDirectory(prefix="mlc-provider-") as directory, ExitStack() as cleanup:
            root = Path(directory)
            instance = local.Installation(root / "state", cleanup)
            source, cert, uri = local.fixture(root / "source", cleanup, image=image,
                                              seed=Path(__file__).with_name("seed.js").read_text())
            version = local.docker("exec", source, "mongod", "--version").splitlines()[0]
            print(f"Native MongoDB {version.removeprefix('db version v')} over TLS", flush=True)
            instance.run("up", *instance.ports, "--owner", local.OWNER, "--archive", archive, "--ca-file", cert)
            instance.attach(source)
            instance.change_password("initial-owner-password")
            metadata = local.request(instance.gateway, "GET", "/version")
            expect(metadata["version"], local.CURRENT, "Candidate version")
            instance.admin("connections", {"id": "demo", "databases": {"sales": ["orders", "shipping_zones"]},
                                           "uri": uri}, 201)

            def admin(method, endpoint, body, status):
                return instance.admin(endpoint, body, status, method)

            def api(secret, method, path, body, status):
                return local.request(instance.gateway, method, path, body, status, **{"X-MLC-Token": secret})

            check_reporting(api, admin, "sales")


def firestore():
    from capacity_auth import rehearsal_clients
    from report_smoke import request

    host, transport, owner = rehearsal_clients()

    def admin(method, endpoint, body, status):
        return request(host, method, "/api/v1/admin/" + endpoint, owner, body, status)

    def api(secret, method, path, body, status):
        return request(host, method, path, {**transport, "X-MLC-Token": secret}, body, status)

    print("Firestore Enterprise with MongoDB compatibility, private rehearsal", flush=True)
    check_reporting(api, admin, "mlc-sandbox")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest="mode", required=True)
    modes.add_parser("native").add_argument("archive", type=Path)
    modes.add_parser("firestore")
    args = parser.parse_args()
    if not __debug__:
        parser.error("Use Python with assertions enabled.")
    os.umask(0o077)
    try:
        if args.mode == "native":
            native(args.archive.resolve())
        else:
            firestore()
    except (RuntimeError, DrillError) as err:
        parser.exit(1, f"{err}\n")
    except (OSError, KeyError, TypeError, ValueError, subprocess.SubprocessError):
        parser.exit(1, "Provider test failed. Check dependencies, fixture and deployment settings.\n")
