#!/usr/bin/env python3
"""Run the sustained four-reader workload against a disposable standalone release."""
import argparse
from contextlib import ExitStack
from datetime import datetime, timedelta, timezone
import http.client
import json
import os
from pathlib import Path
import tempfile

import selfhost_smoke as local
import capacity
import capacity_resources
from benchmark_seed import ORDER_COUNT, order
from reference_seed import REGIONS
from reviewed_grants import reviewed_grants
from sales_report import DATASET, DEFINITION, FIELDS


def seed():
    rows = [order(i) for i in range(1, ORDER_COUNT + 1)]
    regions = [{"_id": name, "territory": label} for name, label in REGIONS.items()]
    return """
        const orders = db.getSiblingDB('mlc-sandbox');
        const rows = %s;
        for (const row of rows) row.orderedAt = ISODate(row.orderedAt);
        orders.bench_orders.insertMany(rows);
        db.getSiblingDB('mlc-reference').regions.insertMany(%s);
        orders.createUser({user:'reader', pwd:require('fs').readFileSync('/seed/password','utf8'),
                           roles:['read', {role:'read', db:'mlc-reference'}]});
    """ % (json.dumps(rows, default=lambda d: d.isoformat() + "Z"), json.dumps(regions))


def measure(archive):
    with tempfile.TemporaryDirectory(prefix="mlc-capacity-") as tmp, ExitStack() as cleanup:
        root = Path(tmp)
        source, cert, uri = local.fixture(root / "source", cleanup, seed=seed())
        instance = local.Installation(root / "workspace", cleanup)
        instance.run("up", *instance.ports, "--owner", local.OWNER, "--archive", archive, "--ca-file", cert,
                     **local.HANDOFF)
        instance.attach(source)
        cleanup.callback(local.docker, "network", "disconnect", instance.project + "_default", source)
        build = local.request(instance.gateway, "GET", "/version")
        if build["version"] != local.CURRENT:
            raise RuntimeError("Unexpected standalone release.")
        instance.change_password("initial-owner-password")
        instance.admin("connections", {"id": DEFINITION["connectionId"], "uri": uri.replace("/sales?", "/mlc-sandbox?"),
                                       "databases": {"mlc-sandbox": ["bench_orders"], "mlc-reference": ["regions"]}}, 201)
        instance.admin("workspace/open", DEFINITION, 201)
        grants = reviewed_grants([{"datasetId": DATASET, "fields": FIELDS}], instance.admin)
        expires = (datetime.now(timezone.utc) + timedelta(minutes=10)).isoformat()
        readers = []
        for index in range(4):
            issued = instance.admin("tokens", {"label": f"reader-{index}", "grants": grants, "expiresAt": expires}, 201)
            headers = {"X-MLC-Token": issued["secret"]}
            cleanup.callback(local.request, instance.reporting, "GET", "/api/v1/connections", expected=401, **headers)
            cleanup.callback(instance.admin, "tokens/" + issued["token"]["id"], {}, 204, "DELETE")
            readers.append(headers)
        if len({r["X-MLC-Token"] for r in readers}) != 4:
            raise RuntimeError("Expected distinct keys.")
        capacity.emit("start", profile="standalone", version=build["version"], revision=build["revision"])
        observations = []
        if not capacity.sustained_run(f"127.0.0.1:{instance.reporting}", readers,
                                      connection_factory=http.client.HTTPConnection, observations=observations):
            return False
        logs = local.docker("logs", instance.service("gateway")).splitlines()
        try:
            metrics = capacity_resources.managed_reuse(observations, (json.loads(line) for line in logs))
        except capacity_resources.EvidenceError as exc:
            capacity.emit("failure", profile="standalone", reason=str(exc))
            return False
        capacity.emit("source_pools", profile="standalone", managed=metrics)
        return True


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Run with Python assertions enabled.")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path, help="Candidate Docker archive with adjacent SHA256SUMS")
    os.umask(0o077)
    passed = measure(parser.parse_args().archive)
    capacity.emit("finish", profile="standalone", passed=passed)
    if not passed:
        parser.exit(1, "The standalone capacity acceptance criteria were not met.\n")
