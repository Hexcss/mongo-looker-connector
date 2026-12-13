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


class ResourceTest(unittest.TestCase):
    def test_sustained_requires_every_paired_wave_and_batches_logs(self):
        events = [{"event": "start", "utc": stamp(0), "profile": "sustained"}]
        for i in range(122):
            events.append({"event": "wave", "profile": "sustained", "phase": "repeat" if i % 2 else "first",
                           "wave": i // 2 + 1, "overlap_ms": 40,
                           "samples": [{"request_id": f"{4*i+j:032x}", "status": 200} for j in range(4)]})
        events.append({"event": "finish", "utc": stamp(370), "passed": True})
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
