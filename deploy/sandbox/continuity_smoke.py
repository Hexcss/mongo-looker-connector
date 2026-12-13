#!/usr/bin/env python3
"""Exercise shared reporting credentials through both catalog implementations."""
import json
import os
import secrets
import subprocess
import time
from contextlib import ExitStack
from datetime import datetime, timezone
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from audit_smoke import events, successful
from console import _gcloud
from reviewed_grants import reviewed_grants
from report_smoke import request, sandbox_clients


def verify(admin, query, uri, database, origin=None):
    """Use only the disposable connection, publications and tokens created here."""
    name = "continuity-" + secrets.token_hex(6)
    source = dict(connectionId=name, database=database, collection="orders")
    foreign = "shipping_zones"
    namespaces = {database: ["orders", foreign]}
    joined, simple = name + "-joined", name + "-simple"
    fields = [dict(name="amount", type="NUMBER"), dict(name="orderedAt", type="YEAR_MONTH_DAY_SECOND")]
    match = {"$match": {"amount": 42}}
    lookup = {"$lookup": {"from": foreign, "localField": "_id", "foreignField": "_id", "as": "zone"}}
    single = dict(source, id=simple, pipeline=[match], fields=fields)
    definition = dict(source, id=joined, pipeline=[match, lookup, {"$unwind": "$zone"},
                      {"$project": {"region": "$zone.region", "orderedAt": 1, "amount": 1}}],
                      fields=fields + [dict(name="region", type="TEXT")])
    dates = dict(field="orderedAt", startDate="2026-11-01", endDate="2026-11-01")
    chart = dict(connectionId="@datasets", database="published", collection=joined,
                 fields=["amount"], dateRange=dates, filters={"region": "EU-South"}, chartOrder=True)
    other = dict(chart, collection=simple, filters={})
    grants = [dict(datasetId=joined, fields=["amount", "orderedAt", "region"]),
              dict(datasetId=simple, fields=["amount", "orderedAt"])]
    expected = {"fields": ["amount"], "rows": [[42]]}
    with ExitStack() as cleanup:
        record = admin("POST", "connections", dict(id=name, uri=uri, databases=namespaces), 201)
        cleanup.callback(lambda: admin("DELETE", "connections/" + name, dict(revision=record["revision"]), 204))

        def validate(filters):
            return admin("POST", "datasets/validate",
                         dict(definition, reportFields=["amount"], filters=filters, dateRange=dates))

        assert validate(chart["filters"]) == dict(valid=True, rowCount=1, empty=False,
                                                  reportFields=["amount"], missingFields=[])
        assert validate({"region": "no-such-region"})["empty"]
        incompatible = dict(single, fields=[dict(name="amount", type="BOOLEAN")])
        for path in ("datasets/validate", "datasets"):
            admin("POST", path, incompatible, 400)
        revisions = {}
        for data in (single, definition):
            key = data["id"]
            revisions[key] = admin("POST", "datasets", data, 201)["revision"]
            cleanup.callback(lambda key=key: admin("DELETE", "datasets/" + key, dict(revision=revisions[key]), 204))

        active = set()

        def revoke(key):
            if key in active:
                admin("DELETE", "tokens/" + key, {}, 204)
                active.remove(key)

        def issue(path="tokens", **body):
            if path == "tokens":
                body["grants"] = reviewed_grants(body["grants"], lambda resource: admin("GET", resource))
            result = admin("POST", path, dict(label=name, **body), 201)
            key = result["token"]["id"]
            active.add(key)
            cleanup.callback(revoke, key)
            return key, result["secret"]

        def warm(secret, body=chart):
            assert query(secret, body) == expected
            assert query(secret, body, cache="HIT") == expected

        old, first = issue(grants=grants)
        new, replacement = issue("tokens/" + old + "/rotate")
        history = events(admin("GET", "audit"), first, replacement, uri, "$lookup", "EU-South")
        successful(history, "operator" if origin else admin("GET", "me")["id"], "reporting.rotate", old, new)
        for secret in (first, replacement):
            for body in (chart, other):
                warm(secret, body)
        if origin:
            configs = []
            for key in (simple, joined):
                handoff = admin("GET", "workspace/looker/" + key)
                config = parse_qs(urlsplit(handoff["url"]).query)["connectorConfig"][0]
                assert json.loads(config)["collection"] == key
                configs.append(config)
            # Exercise the same generic connector user properties for both saved
            # configurations, without touching anyone's real Google credentials.
            subprocess.run(["node", str(Path(__file__).with_name("workspace_connector.mjs"))], check=True,
                           input=json.dumps(dict(origin=origin, key=first, replacement=replacement,
                                                 connectorConfig=configs[0], secondConfig=configs[1])), text=True)
            warm(first)
        revoke(old)
        for body in (chart, other):
            query(first, body, 401)
            warm(replacement, body)
        print("PASS two shared data sources, verified overlap, immediate denial after revocation", flush=True)

        expiring, short = issue(grants=grants)
        end = time.time() + 8
        admin("PUT", "tokens/" + expiring, {"expiresAt": datetime.fromtimestamp(end, timezone.utc).isoformat()}, 204)
        warm(short)
        time.sleep(max(0, end - time.time() + 0.3))
        query(short, chart, 401)
        warm(replacement)
        admin("POST", "tokens/" + expiring + "/rotate", {}, 409)
        print("PASS undated key migration and expiration before the next cached read", flush=True)

        change = dict(id=name, revision=record["revision"], databases={database: ["orders"]})
        preview = admin("POST", "impact", dict(connection=change))
        assert [d["id"] for d in preview["datasets"]] == [joined]
        assert any(g["target"] == joined and g["status"] == "invalidated" and g["partial"]
                   for g in preview["grants"])
        warm(replacement)
        record = admin("PUT", "connections/" + name, change)
        query(replacement, chart, 404)
        warm(replacement, other)
        record = admin("PUT", "connections/" + name, dict(revision=record["revision"], databases=namespaces))
        warm(replacement)
        print("PASS removal of joined source, unaffected grant and restoration", flush=True)

        issue(grants=[source])
        proposal = dict(definition, revision=revisions[joined],
                        fields=definition["fields"] + [dict(name="_id", type="TEXT")])
        preview = admin("POST", "impact", dict(dataset=proposal))
        assert preview["fields"] == [{"name": "_id", "after": "TEXT"}]
        assert {"invalidated", "raw"} <= {g["status"] for g in preview["grants"]}
        warm(replacement)
        prior = reviewed_grants(grants, lambda path: admin("GET", path))
        revisions[joined] = admin("PUT", "datasets/" + joined, proposal)["revision"]
        admin("POST", "tokens", dict(label=name, grants=prior), 409)
        query(replacement, chart, 404)
        warm(replacement, other)
        rotate = "tokens/" + new + "/rotate"
        admin("POST", rotate, {}, 409)
        info = next(t for t in admin("GET", "tokens")["tokens"] if t["id"] == new)
        assert info["staleGrants"] == [grants[0]] and info["replaces"] == old
        expanded = [dict(grants[0], fields=grants[0]["fields"] + ["_id"])]
        admin("POST", rotate, dict(approval=info["approval"], grants=expanded), 400)
        _, approved = issue(rotate, approval=info["approval"], grants=grants)
        for body in (chart, other):
            warm(approved, body)
        query(approved, dict(chart, fields=["_id"]), 400)
        revoke(new)
        print("PASS revision approval, intentional field restrictions and unchanged shared access", flush=True)


def sandbox():
    host, transport, operator = sandbox_clients()
    project, account = os.environ["PROJECT_ID"], os.environ["OPERATOR_ACCOUNT"]
    region = os.getenv("TF_VAR_region", "europe-west1")
    database = "mlc-sandbox"
    info = json.loads(_gcloud(project, account, "firestore", "databases", "describe",
                              "--database=" + database, "--format=json"))
    uri = (f"mongodb://{info['uid']}.{region}.firestore.goog:443/{database}"
           "?loadBalanced=true&tls=true&retryWrites=false&authMechanism=MONGODB-OIDC"
           "&authMechanismProperties=ENVIRONMENT:gcp,TOKEN_RESOURCE:FIRESTORE")

    def admin(method, path, body=None, expected=200):
        return request(host, method, "/api/v1/admin/" + path, operator, body, expected)

    def query(secret, body, expected=200, cache=None):
        return request(host, "POST", "/api/v1/query", {**transport, "X-MLC-Token": secret}, body, expected, cache)

    verify(admin, query, uri, database, os.environ["HOSTED_CONSOLE_URL"])


if __name__ == "__main__":
    sandbox()
