"""Offline gateway pool and Monitoring evidence checks."""
from contextlib import redirect_stdout
from io import StringIO
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import capacity_resources as c


def stamp(seconds):
    return f"2026-11-18T12:{seconds // 60:02}:{seconds % 60:02}Z"


def build():
    events = [{"event": "start", "utc": stamp(30), "profile": "sandbox"}]
    logs = []
    for i in range(16):
        profile = "static" if i % 4 < 2 else "managed"
        samples = []
        for j in range(4):
            rid = f"{i * 4 + j:032x}"
            samples.append({"request_id": rid, "status": 200})
            counters = {"static": {"created": 3, "open": 2, "peak": 3},
                        "managed": {"created": 2 * i, "open": 0, "peak": 4}}
            logs.append({"resource": {"labels": {"service_name": "mlc-sandbox", "location": "europe-west1",
                                                   "revision_name": "mlc-sandbox-00001-aaa"}},
                         "labels": {"instanceId": f"private-{j % 2}"}, "timestamp": stamp(32 + i),
                         "jsonPayload": {"request_id": rid, "status": 200, "source_pools": counters}})
        events.append({"event": "wave", "profile": profile, "samples": samples})
    events.append({"event": "finish", "utc": stamp(70), "passed": True})
    return events, logs


def sustained():
    events = [{"event": "start", "utc": stamp(0), "profile": "rehearsal-sustained"}]
    logs = []
    for i in range(122):
        samples = []
        for j in range(4):
            sample = {"request_id": f"{4*i+j:032x}", "status": 200, "outcome": "ok",
                      "cache": "HIT" if i % 2 else "MISS"}
            samples.append(sample)
            pool = {"created": 4, "ready": 4, "open": 4, "peak": 4}
            logs.append({"resource": {"labels": {"service_name": "mlc-rehearsal-gateway", "location": "europe-west1",
                                                 "revision_name": "mlc-rehearsal-gateway-00001-aaa"}},
                         "labels": {"instanceId": "private-id"}, "timestamp": stamp(1 + i * 3).replace("Z", f".{j}00Z"),
                         "jsonPayload": {"request_id": sample["request_id"], "cache": sample["cache"],
                                         "status": 200, "route": "POST /api/v1/query", "service": "gateway",
                                         "source_pools": {"static": dict(pool), "managed": pool}}})
        events.append({"event": "wave", "profile": "sustained", "phase": "repeat" if i % 2 else "first",
                       "wave": i // 2 + 1, "overlap_ms": 40, "samples": samples})
    events.append({"event": "finish", "utc": stamp(370), "passed": True})
    return events, logs


class ResourceTest(unittest.TestCase):
    def test_sustained_requires_every_paired_wave_and_batches_logs(self):
        events, _ = sustained()
        events[0]["profile"] = "sustained"
        run = c.workload(events)
        self.assertEqual(len(run["ids"]), 488)
        self.assertEqual(run["service"], "mlc-sandbox")
        events[0]["profile"] = "rehearsal-sustained"
        self.assertEqual(c.workload(events)["service"], "mlc-rehearsal-gateway")
        with patch("capacity_resources._gcloud", return_value="[{}]") as fetch:
            self.assertEqual(len(c.log_rows(run, "project", "user", "europe-west1")), 7)
            for call in fetch.call_args_list:
                self.assertLessEqual(call.args[4].count(" OR "), 79)
        events[2]["phase"] = "first"
        with self.assertRaises(c.EvidenceError):
            c.workload(events)

    def test_counter_deltas_per_instance_without_identifiers(self):
        events, logs = build()
        run = c.workload(events)
        result = c.pools(run, list(reversed(logs)), "europe-west1")
        self.assertEqual(result["instances"], 2)
        self.assertEqual(result["samples"], 64)
        self.assertEqual(result["static"]["created_delta"], 0)
        self.assertEqual(result["managed"]["created_delta"], 60)
        self.assertEqual(result["managed"]["peak_per_instance"], 4)
        self.assertEqual(result["static"]["open_last_sum"], 4)
        self.assertNotIn("private-", json.dumps(result))

    def test_sustained_private_workload_requires_bounded_managed_reuse(self):
        events, logs = sustained()
        run = c.workload(events)
        last = logs[-1]["jsonPayload"]["source_pools"]["managed"]
        # Cloud Logging represents jsonPayload numbers as doubles.
        last.update(created=12.0, ready=12.0)
        result = c.pools(run, list(reversed(logs)), "europe-west1")
        self.assertEqual(result["managed"]["created_delta"], 8)
        self.assertEqual(result["managed"]["ready_last"], 12)
        last.update(created=13, ready=13)
        with self.assertRaises(c.EvidenceError):
            c.pools(run, logs, "europe-west1")

    def test_standalone_correlates_only_measured_queries(self):
        events, logs = sustained()
        samples = [s for wave in events[1:-1] for s in wave["samples"]]
        payloads = [{"request_id": "unrelated"}] + [log["jsonPayload"] for log in logs]
        self.assertEqual(c.managed_reuse(samples, payloads)["created_delta"], 0)
        for invalid in (payloads[:-1], payloads + payloads[-1:]):
            with self.assertRaises(c.EvidenceError):
                c.managed_reuse(samples, invalid)

    def test_sustained_churn_silent_counters_and_unrelated_traffic_cannot_pass(self):
        for problem in ("request_owned", "inactive", "not_ready", "invalid", "reset", "restart",
                        "cache", "no_misses", "failed_run"):
            events, logs = sustained()
            if problem == "request_owned":
                for i, log in enumerate(logs):
                    count = 4 * (1 + i // 8)
                    log["jsonPayload"]["source_pools"]["managed"].update(created=count, ready=count, open=0)
            if problem == "inactive":
                for log in logs:
                    log["jsonPayload"]["source_pools"]["managed"].update(created=0, ready=0, peak=0, open=0)
            if problem == "not_ready":
                del logs[-1]["jsonPayload"]["source_pools"]["managed"]["ready"]
            if problem == "invalid":
                logs[-1]["jsonPayload"]["source_pools"]["managed"]["open"] = 1.5
            if problem == "reset":
                logs[-1]["jsonPayload"]["source_pools"]["managed"]["ready"] = 1
            if problem == "restart":
                logs[-1]["labels"]["instanceId"] = "replacement"
            if problem == "cache":
                logs[-1]["jsonPayload"]["cache"] = "MISS"
            if problem == "no_misses":
                events[1]["samples"][0]["cache"] = logs[0]["jsonPayload"]["cache"] = "HIT"
            if problem == "failed_run":
                events[-1]["passed"] = False
            with self.subTest(problem=problem), self.assertRaises(c.EvidenceError):
                c.pools(c.workload(events), logs, "europe-west1")

    def test_public_sustained_workload_has_no_managed_source_requirement(self):
        events, logs = sustained()
        events[0]["profile"] = "sustained"
        for log in logs:
            log["resource"]["labels"].update(service_name="mlc-sandbox", revision_name="mlc-sandbox-00001-aaa")
            log["jsonPayload"]["source_pools"]["managed"].update(created=0, ready=0, peak=0, open=0)
        result = c.pools(c.workload(events), logs, "europe-west1")
        self.assertEqual(result["managed"]["open_last_sum"], 0)

    def test_missing_duplicated_mixed_and_reset_logs_fail_closed(self):
        for problem in ("missing", "extra", "revision", "reset", "id"):
            events, logs = build()
            if problem == "missing":
                logs.pop()
            if problem == "extra":
                logs.append(logs[-1])
            if problem == "revision":
                logs[-1]["resource"]["labels"]["revision_name"] = "mlc-sandbox-00002-aaa"
            if problem == "reset":
                logs[-1]["jsonPayload"]["source_pools"]["managed"]["created"] = 0
            if problem == "id":
                events[1]["samples"][0]["request_id"] = "invalid"
            with self.subTest(problem=problem), self.assertRaises(ValueError):
                c.pools(c.workload(events), logs, "europe-west1")

    def test_overlap_weighting_and_missing_metrics(self):
        run = c.workload(build()[0])
        def point(start, count, mean):
            return {"interval": {"startTime": stamp(start), "endTime": stamp(start + 60)},
                    "value": {"distributionValue": {"mean": mean, "count": str(count)}}}
        metrics = {"timeSeries": [{"points": [point(0, 3, .40), point(60, 2, .30), point(120, 2, .95)]},
                                  {"points": [point(0, 1, .80)]}]}
        self.assertEqual(c.usage(run, metrics), {"minutes": 2, "peak_mean_percent": 50.0})
        with self.assertRaises(ValueError):
            c.usage(run, {"timeSeries": []})

    def test_isolated_burst_need_not_have_gateway_ids_for_cloud_run_rejections(self):
        events, _ = build()
        events[0]["profile"] = "rehearsal"
        wave = {"event": "wave", "profile": "rehearsal", "samples": events[1]["samples"] +
                [{"status": 429, "request_id": None}] * 9}
        run = c.workload([events[0], wave, events[-1]])
        self.assertEqual(run["service"], "mlc-rehearsal-gateway")
        self.assertEqual(len(run["ids"]), 4)

    def test_offline_cli_does_not_use_cloud_or_emit_ids(self):
        events, logs = build()
        point = {"interval": {"startTime": stamp(0), "endTime": stamp(60)},
                 "value": {"distributionValue": {"mean": 0.30, "count": "4"}}}
        metric = {"timeSeries": [{"points": [point]}]}
        output = StringIO()
        with tempfile.TemporaryDirectory() as work:
            evidence, saved = Path(work) / "run", Path(work) / "metrics"
            evidence.write_text("\n".join(map(json.dumps, events)))
            saved.write_text(json.dumps({"logs": logs, "cpu": metric, "memory": metric}))
            with patch("sys.argv", ["check", str(evidence), "--offline", str(saved)]), \
                    patch.dict("os.environ", {}, clear=True), redirect_stdout(output):
                c.main()
        self.assertNotIn("private-", output.getvalue())
        self.assertNotIn("request_id", output.getvalue())
        gateway, cpu, memory = map(json.loads, output.getvalue().splitlines())
        self.assertEqual(gateway["gateway"]["samples"], 64)
        self.assertEqual(cpu["cpu"]["peak_mean_percent"], 30.0)
        self.assertEqual(memory["memory"]["minutes"], 1)
