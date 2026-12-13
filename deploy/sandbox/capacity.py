#!/usr/bin/env python3
"""Measure a bounded four-reader sales workload or one isolated rehearsal burst."""
import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from datetime import datetime, timedelta, timezone
from decimal import Decimal
import http.client
import json
from math import ceil
import os
import re
import secrets
from statistics import median
import subprocess
from threading import Barrier, BrokenBarrierError
from time import monotonic, perf_counter_ns, sleep

from benchmark_seed import REGIONS
from capacity_auth import rehearsal_clients
from console import _gcloud
from reviewed_grants import reviewed_grants
from rehearsal import DrillError
from report_smoke import request, sandbox_clients
from sales_report import DATASET, DEFINITION, FIELDS, expected_rows

TYPES = {"firstOrderAt": "YEAR_MONTH_DAY_SECOND", "region": "TEXT", "channel": "TEXT",
         "orders": "NUMBER", "revenueEUR": "NUMBER"}
P95_MS = {"first": 5000, "repeat": 2000}
ROUNDS, INTERVAL = 61, 6  # Six minutes from the first to last scheduled wave pair.
ADMIN = "/api/v1/admin/"
QUERY = "/api/v1/query"
DATABASE = "mlc-sandbox"


def emit(event, **details):
    print(json.dumps({"event": event, "utc": datetime.now(timezone.utc).isoformat(), **details}), flush=True)


def classify(status, cache, raw, expected, want_cache):
    """Compare every ordered row. The ledger contains cents, the API returns euros."""
    if status == 429:
        return "rejected"
    if status in (408, 504):
        return "timeout"
    if status != (400 if expected is None else 200):
        return "unexpected_status"
    try:
        actual = json.loads(raw, parse_float=Decimal)
        if expected is None:
            if cache is None and set(actual) == {"error"} and actual["error"]["code"] == "invalid_request":
                return "denied"
            return "mismatch"
        if actual["fields"] != expected["fields"]:
            return "mismatch"
        rows = actual["rows"]
        if "revenueEUR" in actual["fields"]:
            for row in rows:
                if type(row[-1]) not in (int, Decimal):
                    return "mismatch"
                row[-1] *= 100
        if rows != expected["rows"] or any(isinstance(v, bool) for row in rows for v in row):
            return "mismatch"
    except (ValueError, KeyError, TypeError, IndexError, ArithmeticError):
        return "mismatch"
    return "ok" if cache == want_cache else "cache_error"


def summary(samples):
    times = sorted(s["ms"] for s in samples)
    return dict(n=len(times), median_ms=round(median(times), 2), p95_ms=times[ceil(.95 * len(times)) - 1],
                outcomes=Counter(s["outcome"] for s in samples),
                cache=Counter(s["cache"] for s in samples if s["cache"]))


def run_wave(host, profile, phase, wave, jobs, *, connection_factory=None):
    """Simultaneous dispatch. Stop timers at the last response byte before checking rows."""
    barrier = Barrier(len(jobs), timeout=5)

    def send(job):
        headers, body, expected, cache = job
        payload = json.dumps(body)
        client = (connection_factory or http.client.HTTPSConnection)(host, timeout=30)
        status, observed, rid = None, None, ""
        barrier.wait()
        start = perf_counter_ns()
        try:
            client.request("POST", QUERY, payload, {**headers, "Content-Type": "application/json"})
            response = client.getresponse()
            status = response.status
            observed = response.getheader("X-MLC-Cache")
            rid = response.getheader("X-Request-ID", "")
            raw = response.read(2 * 1024 * 1024 + 1)
            end = perf_counter_ns()
            outcome = classify(status, observed, raw, expected, cache)
        except (OSError, http.client.HTTPException) as exc:
            end = perf_counter_ns()
            outcome = "timeout" if isinstance(exc, TimeoutError) else "transport_error"
        finally:
            client.close()
        sample = dict(ms=round((end - start) / 1e6, 2), status=status, outcome=outcome,
                      request_id=rid if re.fullmatch(r"[a-f0-9]{32}", rid) else None,
                      cache=observed if observed in ("MISS", "HIT") else None)
        return start, end, sample

    with ThreadPoolExecutor(max_workers=len(jobs)) as pool:
        starts, ends, samples = zip(*pool.map(send, jobs))
    # A barrier synchronizes release, but dispatch can still be staggered.
    # Require all timed client requests to have been in flight together.
    overlap_ns = max(0, min(ends) - max(starts))
    emit("wave", profile=profile, phase=phase, wave=wave, samples=samples,
         spread_ms=round((max(starts) - min(starts)) / 1e6, 2),
         overlap_ms=overlap_ns / 1e6 if len(jobs) > 1 else None)
    if len(jobs) > 1 and not overlap_ns:
        emit("failure", profile=profile, phase=phase, wave=wave, reason="no_request_overlap")
        raise RuntimeError("The timed requests did not overlap.")
    return samples


def compare_definition(key, connection):
    # Reuse the published sales rollup, excluding the secondary database endpoint
    # because managed connections have a single URI.
    match, group, _, _, project, sort = DEFINITION["pipeline"]
    projection = {k: v for k, v in project["$project"].items() if k != "territory"}
    return dict(id=key, connectionId=connection, database=DATABASE, collection="bench_orders",
                fields=[dict(name=k, type=v) for k, v in TYPES.items()],
                pipeline=[match, group, {"$project": projection}, sort])


def sales_case(rows, dataset, region=None, narrow=False):
    fields = FIELDS if dataset == DATASET else list(TYPES)
    body = dict(connectionId="@datasets", database="published", collection=dataset,
                fields=fields, chartOrder=True)
    dates = dict(field="firstOrderAt", startDate="2026-11-01", endDate="2026-11-15" if narrow else "2026-11-30")
    body["dateRange"] = dates
    if region:
        body["dimensionFilters"] = [[dict(field="region", type="TEXT", values=[region])]]
        rows = [r for r in rows if r[1] == region]
    if narrow:
        body["dimensionFilters"].append([dict(field="channel", type="TEXT", values=["web"])])
        rows = [r for r in rows if r[3] == "web" and r[0][:8] <= "20261115"]
    if dataset != DATASET:
        rows = [r[:2] + r[3:] for r in rows]
    return body, {"fields": fields, "rows": rows}


def regional_run(host, names, readers):
    ledger = expected_rows()
    groups = {(name, phase): [] for name in names for phase in P95_MS}
    # Alternate which connection type runs first to distribute warm-up costs.
    for index in range(4):
        for profile in (list(names) if index % 2 == 0 else list(reversed(names))):
            cases = [sales_case(ledger, names[profile], REGIONS[(i + index) % 4]) for i in range(4)]
            for phase, cache in (("first", "MISS"), ("repeat", "HIT")):
                jobs = [(reader, body, rows, cache) for reader, (body, rows) in zip(readers, cases, strict=True)]
                samples = run_wave(host, profile, phase, index + 1, jobs)
                groups[profile, phase].extend(samples)
                if any(s["outcome"] != "ok" for s in samples):
                    emit("failure", profile=profile, phase=phase, **summary(samples))
                    return False
    passed = True
    for (profile, phase), samples in groups.items():
        stats = summary(samples)
        good = stats["n"] == 16 and stats["p95_ms"] <= P95_MS[phase]
        emit("summary", profile=profile, phase=phase, target_met=good, **stats)
        passed &= good
    return passed


def issue(cleanup, gateway, admin, host, transport, grants):
    payload = dict(label="capacity-" + secrets.token_hex(6), grants=grants,
                   expiresAt=(datetime.now(timezone.utc) + timedelta(minutes=10)).isoformat())
    issued = request(gateway, "POST", ADMIN + "tokens", admin, payload, 201)
    token_id = issued["token"]["id"]
    if not re.fullmatch(r"[a-f0-9]{32}", token_id):
        raise RuntimeError("Malformed credential ID")
    headers = {**transport, "X-MLC-Token": issued["secret"]}
    # ExitStack runs these in reverse order, even after a later assertion fails.
    cleanup.callback(request, host, "GET", "/api/v1/connections", headers, None, 401)
    cleanup.callback(request, gateway, "DELETE", ADMIN + "tokens/" + token_id, admin, None, 204)
    return headers


def joined_run(host, readers):
    ledger = expected_rows()
    for phase, region, narrow, totals in (("all", None, False, (360, 10000, 152401536)),
                                          ("filtered", "North", True, (15, 408, 6221517))):
        body, expected = sales_case(ledger, DATASET, region, narrow)
        rows = expected["rows"]
        if (len(rows), sum(r[-2] for r in rows), sum(r[-1] for r in rows)) != totals:
            raise RuntimeError("Unexpected sales fixture")
        jobs = [(reader, body, expected, "MISS") for reader in readers]
        results = run_wave(host, "published", phase, 1, jobs)
        emit("summary", profile="published", phase=phase, orders=totals[1], cents=totals[2], **summary(results))
        if any(s["outcome"] != "ok" for s in results):
            return False

    return True


def restricted_run(host, readers):
    body, expected = sales_case(expected_rows(), DATASET, "North", True)
    scope = readers[-1]
    schema = request(host, "POST", "/api/v1/schema", scope,
                     dict(connectionId="@datasets", database="published", collection=DATASET))
    if {f["name"] for f in schema["fields"]} != set(FIELDS[:-1]):
        return False
    jobs = [(r, body, expected, "HIT") for r in readers[:-1]] + [(scope, body, None, None)]
    samples = run_wave(host, "published", "restricted", 1, jobs)
    if [s["outcome"] for s in samples] != ["ok", "ok", "ok", "denied"]:
        return False
    # Distinguish a real field restriction from an unusable key or bad filter.
    partial = dict(body, fields=FIELDS[:-1])
    result = request(host, "POST", QUERY, scope, partial, cache="MISS")
    return result == {"fields": FIELDS[:-1], "rows": [r[:-1] for r in expected["rows"]]}


def sustained_case(ledger, index, reader, dataset=DATASET):
    # Each reader sees a new region/date pair even if the cache retains all prior results.
    region = REGIONS[(reader + index) % 4]
    body, expected = sales_case(ledger, dataset, region)
    end = f"2026-11-{30 - index // 4:02d}"
    body["dateRange"]["endDate"] = end
    expected["rows"] = [r for r in expected["rows"] if r[0][:8] <= end.replace("-", "")]
    return body, expected


def sustained_run(host, readers, *, connection_factory=None, dataset=DATASET, observations=None):
    ledger = expected_rows()
    groups = {phase: [] for phase in P95_MS}
    start = monotonic()
    for index in range(ROUNDS):
        wait = start + index * INTERVAL - monotonic()
        if wait > 0:
            sleep(wait)
        cases = [sustained_case(ledger, index, i, dataset) for i in range(4)]
        for phase, cache in (("first", "MISS"), ("repeat", "HIT")):
            jobs = [(key, body, expected, cache) for key, (body, expected) in zip(readers, cases, strict=True)]
            samples = run_wave(host, "sustained", phase, index + 1, jobs, connection_factory=connection_factory)
            groups[phase].extend(samples)
            if observations is not None:
                observations.extend(samples)
            if any(s["outcome"] != "ok" for s in samples):
                emit("failure", profile="sustained", phase=phase, wave=index + 1, **summary(samples))
                return False
        if monotonic() - start > (index + 1) * INTERVAL:
            emit("failure", profile="sustained", wave=index + 1, reason="schedule_overrun")
            return False  # Never queue catch-up traffic.
    passed = True
    for phase, samples in groups.items():
        stats = summary(samples)
        good = stats["n"] == ROUNDS * 4 and stats["p95_ms"] <= P95_MS[phase]
        emit("summary", profile="sustained", phase=phase, target_met=good, **stats)
        passed &= good
    return passed


def four_readers(cleanup, gateway, admin, host, transport, dataset, fields):
    grants = reviewed_grants([dict(datasetId=dataset, fields=fields)],
                             lambda path: request(gateway, "GET", ADMIN + path, admin))
    readers = [issue(cleanup, gateway, admin, host, transport, grants) for _ in range(4)]
    if len({r["X-MLC-Token"] for r in readers}) != 4:
        raise RuntimeError("Expected distinct keys.")
    return readers


def sandbox(sustained=False):
    project, account = os.environ["PROJECT_ID"], os.environ["OPERATOR_ACCOUNT"]
    region = os.getenv("TF_VAR_region", "europe-west1")
    if project != "mongo-looker-connector":
        raise RuntimeError("This benchmark requires the synthetic sandbox.")
    gateway, transport, admin = sandbox_clients()
    version = request(gateway, "GET", "/version", transport)
    if version["version"] != os.environ["EXPECTED_VERSION"] or (
            os.getenv("EXPECTED_REVISION") and version["revision"] != os.environ["EXPECTED_REVISION"]):
        raise RuntimeError("Unexpected sandbox build.")
    origin = _gcloud(project, account, "run", "services", "describe", "mlc-console",
                     f"--region={region}", "--format=value(status.url)")
    if not re.fullmatch(r"https://mlc-console-[a-z0-9.-]+\.run\.app", origin):
        raise RuntimeError("Unexpected reporting origin.")
    host = origin.removeprefix("https://")
    if sustained:
        with ExitStack() as cleanup:
            readers = four_readers(cleanup, gateway, admin, host, {}, DATASET, FIELDS)
            return sustained_run(host, readers)
    return managed_fixture(gateway, admin, host, {})


def managed_fixture(gateway, admin, host, transport, *, sustained=False):
    project, account = os.environ["PROJECT_ID"], os.environ["OPERATOR_ACCOUNT"]
    region = os.getenv("TF_VAR_region", "europe-west1")
    uid = _gcloud(project, account, "firestore", "databases", "describe", "--database=" + DATABASE, "--format=value(uid)")
    if not re.fullmatch(r"[a-z0-9-]+", uid) or not re.fullmatch(r"[a-z]+-[a-z]+[0-9]+", region):
        raise RuntimeError("Invalid fixture database.")
    uri = (f"mongodb://{uid}.{region}.firestore.goog:443/{DATABASE}"
           "?loadBalanced=true&tls=true&retryWrites=false&authMechanism=MONGODB-OIDC"
           "&authMechanismProperties=ENVIRONMENT:gcp,TOKEN_RESOURCE:FIRESTORE")
    name = "capacity-" + secrets.token_hex(8)
    datasets = {"static": name + "-static", "managed": name + "-managed"}
    with ExitStack() as cleanup:
        def create(path, definition):
            result = request(gateway, "POST", ADMIN + path, admin, definition, 201)
            cleanup.callback(request, gateway, "DELETE", ADMIN + path + "/" + definition["id"], admin,
                             {"revision": result["revision"]}, 204)

        create("connections", {"id": name, "uri": uri, "databases": {DATABASE: ["bench_orders"]}})
        if sustained:
            create("datasets", compare_definition(name, name))
            readers = four_readers(cleanup, gateway, admin, host, transport, name, list(TYPES))
            return sustained_run(host, readers, dataset=name)
        create("datasets", compare_definition(datasets["static"], "demo"))
        create("datasets", compare_definition(datasets["managed"], name))
        grants = [dict(datasetId=key, fields=list(TYPES)) for key in datasets.values()]
        grants.append(dict(datasetId=DATASET, fields=FIELDS))
        grants = reviewed_grants(grants, lambda path: request(gateway, "GET", ADMIN + path, admin))
        readers = [issue(cleanup, gateway, admin, host, {}, grants) for _ in range(3)]
        # Revoke the fourth key before replacing it with one that cannot read revenue.
        with ExitStack() as fourth:
            all_readers = [*readers, issue(fourth, gateway, admin, host, {}, grants)]
            if len({r["X-MLC-Token"] for r in all_readers}) != 4:
                raise RuntimeError("Expected distinct keys.")
            capacity_met = regional_run(host, datasets, all_readers)
            if not joined_run(host, all_readers):
                return False
        restricted = [dict(grants[-1], fields=FIELDS[:-1])]
        readers.append(issue(cleanup, gateway, admin, host, {}, restricted))
        return restricted_run(host, readers) and capacity_met


def recovery_run(host, transport, reader):
    query = dict(connectionId="demo", database=DATABASE, collection="orders", fields=["_id", "amount"],
                 pipeline=[{"$sort": {"_id": 1}}])
    expected = {"fields": query["fields"], "rows": [["order-001", 42], ["order-002", 17]]}
    job = reader, query, expected, None
    samples = run_wave(host, "rehearsal", "burst", 1, [job] * 12)
    emit("summary", profile="rehearsal", phase="burst", **summary(samples))
    start = perf_counter_ns()
    ready = request(host, "GET", "/ready", transport)
    recovered, = run_wave(host, "rehearsal", "recovery", 1, [job])
    recovery_ms = round((perf_counter_ns() - start) / 1e6, 2)
    emit("recovery", elapsed_ms=recovery_ms, ready=ready == {"status": "ready"})
    return (any(s["outcome"] == "ok" for s in samples)
            and all(s["outcome"] in ("ok", "rejected") for s in samples)
            and ready == {"status": "ready"} and recovered["outcome"] == "ok"
            and max(recovered["ms"], recovery_ms) <= 5000)


def rehearsal(sustained=False):
    host, transport, admin = rehearsal_clients(burst=True)
    if sustained:
        return managed_fixture(host, admin, host, transport, sustained=True)
    with ExitStack() as cleanup:
        grant = dict(connectionId="demo", database=DATABASE, collection="orders")
        reviewed = reviewed_grants([grant], lambda path: request(host, "GET", ADMIN + path, admin))
        reader = issue(cleanup, host, admin, host, transport, reviewed)
        return recovery_run(host, transport, reader)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("profile", choices=["sandbox", "sustained", "rehearsal", "rehearsal-sustained"])
    args = parser.parse_args()
    emit("start", profile=args.profile)
    try:
        if args.profile.startswith("rehearsal"):
            success = rehearsal(args.profile == "rehearsal-sustained")
        else:
            success = sandbox(args.profile == "sustained")
    except (OSError, RuntimeError, TypeError, KeyError, ValueError, DrillError, http.client.HTTPException,
            subprocess.SubprocessError, BrokenBarrierError) as error:
        # Keep upstream error bodies, keys, source URIs and gcloud arguments out of evidence.
        parser.exit(1, f"Capacity verification failed during setup, execution or cleanup ({type(error).__name__}).\n")
    emit("finish", profile=args.profile, passed=success)
    if not success:
        parser.exit(1, "The capacity acceptance criteria were not met. Review the redacted samples.\n")
