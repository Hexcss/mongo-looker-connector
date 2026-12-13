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
import setup_check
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


def check_first_chart(instance):
    """Run the operator guide's handoff and queries through the split standalone services."""
    dataset = setup_check.ORDERS_DATASET
    result = instance.admin("workspace/open", {
        "id": dataset, "connectionId": "demo", "database": "sales", "collection": "orders",
        "pipeline": [{"$project": {"_id": 1, "amount": 1, "orderedAt": 1}}, {"$sort": {"_id": 1}}],
    }, 201)
    setup_check.check_link(result["url"], local.HANDOFF["MLC_LOOKER_CONNECTOR_ID"],
                           local.HANDOFF["MLC_LOOKER_GATEWAY_ORIGIN"], dataset)
    grants = reviewed_grants([{"datasetId": dataset, "fields": list(setup_check.ORDERS_FIELDS)}], instance.admin)
    grant = instance.admin("tokens", {
        "label": "first-chart", "grants": grants,
        "expiresAt": (datetime.now(timezone.utc) + timedelta(minutes=10)).isoformat(),
    }, 201)
    try:
        headers = {"X-MLC-Token": grant["secret"]}
        local.request(instance.reporting, "GET", "/api/v1/admin/me", expected=404, **headers)
        schema = local.request(instance.reporting, "POST", "/api/v1/schema", {
            "connectionId": "@datasets", "database": "published", "collection": dataset,
        }, **headers)
        setup_check.check_schema(schema, setup_check.ORDERS_FIELDS)
        setup_check.verify_orders(lambda body: local.request(instance.reporting, "POST", "/api/v1/query",
                                                             body, **headers))
    finally:
        instance.admin("tokens/" + grant["token"]["id"], {}, 204, "DELETE")
    local.request(instance.reporting, "GET", "/api/v1/connections", expected=401, **headers)
    print("PASS standalone handoff, scoped chart totals 59 and 42, reporting isolation and revocation.", flush=True)


def interactive_chart(instance, uri):
    # This file stays outside both the checkout and the Compose service mounts.
    path = instance.state.parent / "reader-uri"
    with path.open("x", encoding="utf-8") as file:
        file.write(uri + "\n")
    print(f"Disposable workspace · http://127.0.0.1:{instance.console}/ · {local.OWNER}")
    print(f"Initial password file · {instance.state / 'initial-owner-password'}")
    print(f"Read-only source URI file · {path}")
    print(f"State directory · {instance.state}")
    print(f"Forward only the reporting address · 127.0.0.1:{instance.reporting}")
    input("Follow docs/setup-check.md. Remove the HTTPS forwarding rule before pressing Enter to tear down. ")


def native(archive, *, chart_only=False, interactive=False):
    images = (local.MONGO,) if chart_only else (local.MONGO, MONGO_8)
    for image in images:
        with tempfile.TemporaryDirectory(prefix="mlc-provider-") as directory, ExitStack() as cleanup:
            root = Path(directory)
            instance = local.Installation(root / "state", cleanup)
            source, cert, uri = local.fixture(root / "source", cleanup, image=image,
                                              seed=Path(__file__).with_name("seed.js").read_text())
            version = local.docker("exec", source, "mongod", "--version").splitlines()[0]
            print(f"Native MongoDB {version.removeprefix('db version v')} over TLS", flush=True)
            instance.run("up", *instance.ports, "--owner", local.OWNER, "--archive", archive, "--ca-file", cert,
                         **({} if interactive else local.HANDOFF))
            instance.attach(source)
            metadata = local.request(instance.gateway, "GET", "/version")
            expect(metadata["version"], local.CURRENT, "Candidate version")
            if interactive:
                interactive_chart(instance, uri)
                return
            instance.change_password("initial-owner-password")
            instance.admin("connections", {"id": "demo", "databases": {"sales": ["orders", "shipping_zones"]},
                                           "uri": uri}, 201)
            check_first_chart(instance)
            if chart_only:
                return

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
    chart = modes.add_parser("first-chart", help="Test a fresh standalone release with two synthetic orders.")
    chart.add_argument("archive", type=Path)
    chart.add_argument("--interactive", action="store_true", help="Keep the installation open for manual setup.")
    args = parser.parse_args()
    if not __debug__:
        parser.error("Use Python with assertions enabled.")
    os.umask(0o077)
    try:
        if args.mode == "native":
            native(args.archive.resolve())
        elif args.mode == "first-chart":
            if args.interactive and not (sys.stdin.isatty() and sys.stdout.isatty()):
                parser.error("Use a private terminal for interactive setup.")
            native(args.archive.resolve(), chart_only=True, interactive=args.interactive)
        else:
            firestore()
    except (KeyboardInterrupt, EOFError):
        parser.exit(1, "Interrupted. Remove temporary HTTPS forwarding and verify fixture cleanup.\n")
    except (RuntimeError, DrillError, setup_check.SetupError) as err:
        parser.exit(1, f"{err}\n")
    except (OSError, KeyError, TypeError, ValueError, subprocess.SubprocessError):
        parser.exit(1, "Provider test failed. Check dependencies, fixture and deployment settings.\n")
