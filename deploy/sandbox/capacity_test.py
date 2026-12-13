"""Offline checks for exact results, rejection handling and synchronized sampling."""
from contextlib import ExitStack, redirect_stdout
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
from threading import Barrier, Thread
from unittest import TestCase
from unittest.mock import patch

import capacity as c
from sales_report import DATASET, expected_rows


class MeasurementTests(TestCase):
    def test_sustained_cases_rotate_without_reusing_a_key_selection(self):
        ledger = expected_rows()
        seen = [set() for _ in range(4)]
        for wave in range(c.ROUNDS):
            regions = set()
            for reader in range(4):
                body, expected = c.sustained_case(ledger, wave, reader)
                region = body["dimensionFilters"][0][0]["values"][0]
                end = body["dateRange"]["endDate"].replace("-", "")
                self.assertEqual(expected["rows"], [r for r in ledger if r[1] == region and r[0][:8] <= end])
                self.assertTrue(expected["rows"])
                self.assertEqual(body["collection"], DATASET)
                self.assertNotIn((region, end), seen[reader])
                seen[reader].add((region, end))
                regions.add(region)
            self.assertEqual(regions, set(c.REGIONS))

    def test_sustained_run_stops_on_bad_result_and_on_schedule_overrun(self):
        with patch("capacity.run_wave") as wave, redirect_stdout(io.StringIO()):
            for outcome, ms in (("mismatch", 20), ("ok", 6100)):
                wave.reset_mock()
                wave.return_value = [dict(outcome=outcome, ms=ms, cache="MISS")] * 4
                observations = []
                with patch("capacity.monotonic", side_effect=[0, 0, 7, 7, 7]), patch("capacity.sleep"):
                    self.assertFalse(c.sustained_run("test", [{}] * 4, observations=observations))
                self.assertEqual(observations, wave.return_value * wave.call_count)
                self.assertLessEqual(wave.call_count, 2)

    def test_sustained_private_profile_cleans_up_only_its_managed_fixture(self):
        created = []
        deleted = []

        def fake_request(host, method, path, headers, body=None, expected=200, **kwargs):
            self.assertEqual(host, "private")
            if method == "POST":
                created.append((path, body))
                return {"revision": "new"}
            self.assertEqual(method, "DELETE")
            self.assertEqual((body, expected), ({"revision": "new"}, 204))
            deleted.append(path)

        readers = [{"X-MLC-Token": str(i)} for i in range(4)]
        with (patch.dict(c.os.environ, PROJECT_ID="mongo-looker-connector", OPERATOR_ACCOUNT="test",
                         TF_VAR_region="europe-west1"),
              patch("capacity.rehearsal_clients", return_value=("private", {"auth": "iam"}, {})) as clients,
              patch("capacity._gcloud", return_value="fixture"),
              patch("capacity.request", side_effect=fake_request),
              patch("capacity.four_readers", return_value=readers) as issue,
              patch("capacity.sustained_run", return_value=False) as run):
            self.assertFalse(c.rehearsal(sustained=True))
        clients.assert_called_once_with(burst=True)
        name = created[0][1]["id"]
        self.assertTrue(name.startswith("capacity-"))
        self.assertEqual(created[0][1]["databases"], {c.DATABASE: ["bench_orders"]})
        self.assertEqual(created[1][1], c.compare_definition(name, name))
        self.assertEqual(issue.call_args.args[4:], ({"auth": "iam"}, name, list(c.TYPES)))
        run.assert_called_once_with("private", readers, dataset=name)
        self.assertEqual(deleted, [c.ADMIN + kind + "/" + name for kind in ("datasets", "connections")])

    def test_accuracy_requires_every_field_row_and_cent(self):
        expected = {"fields": ["orders", "revenueEUR"], "rows": [[1, 362], [2, 716]]}
        for fields, rows in ((["revenueEUR", "orders"], [[1, 3.62], [2, 7.16]]),
                             (expected["fields"], [[2, 7.16], [1, 3.62]]),
                             (expected["fields"], [[1, 3.61], [2, 7.17]]),
                             (expected["fields"], [[True, 3.62], [2, 7.16]]),
                             (expected["fields"], [[1, 3.62]])):
            raw = json.dumps({"fields": fields, "rows": rows}).encode()
            self.assertEqual(c.classify(200, "MISS", raw, expected, "MISS"), "mismatch")
        raw = b'{"fields":["orders","revenueEUR"],"rows":[[1,3.62],[2,7.16]]}'
        self.assertEqual(c.classify(200, "MISS", raw, expected, "MISS"), "ok")
        self.assertEqual(c.classify(200, "HIT", raw, expected, "MISS"), "cache_error")

    def test_denial_is_not_a_timeout_or_unrelated_error(self):
        denied = b'{"error":{"code":"invalid_request"}}'
        self.assertEqual(c.classify(400, None, denied, None, None), "denied")
        self.assertEqual(c.classify(429, None, b"", {}, None), "rejected")
        self.assertEqual(c.classify(504, None, b"", {}, None), "timeout")
        for code, cache, body in [(400, "HIT", denied), (401, None, denied), (400, None, b'{}'),
                                  (200, "HIT", b'{}'), (400, None, b'{"rows":[],"error":{"code":"invalid_request"}}')]:
            self.assertNotEqual(c.classify(code, cache, body, None, None), "denied")

    def test_summary_separates_errors_and_tracks_all_durations(self):
        rows = [dict(ms=i, cache="MISS" if i <= 8 else "HIT", outcome="ok") for i in range(1, 17)]
        rows += [dict(ms=i, cache=None, outcome=name)
                 for i, name in enumerate(("timeout", "rejected", "mismatch", "denied"), 17)]
        result = c.summary(rows)
        self.assertEqual(result["median_ms"], 10.5)
        self.assertEqual(result["p95_ms"], 19)
        self.assertEqual(result["outcomes"], {"ok": 16, "timeout": 1, "rejected": 1, "mismatch": 1, "denied": 1})
        self.assertEqual(result["cache"], {"HIT": 8, "MISS": 8})

    def test_ledger_and_unjoined_comparison(self):
        ledger = expected_rows()
        cases = [(None, False, (360, 10_000, 152_401_536)), ("North", False, (90, 2_502, 38_129_926)),
                 ("North", True, (15, 408, 6_221_517))]
        for region, narrow, totals in cases:
            body, expected = c.sales_case(ledger, DATASET, region, narrow)
            rows = expected["rows"]
            self.assertEqual((len(rows), sum(r[-2] for r in rows), sum(r[-1] for r in rows)), totals)
            self.assertEqual(body["fields"], expected["fields"])
            if narrow:
                self.assertEqual(body["dateRange"]["endDate"], "2026-11-15")
                self.assertEqual([x[0]["values"] for x in body["dimensionFilters"]], [["North"], ["web"]])
        static, managed = [c.compare_definition("test", name) for name in ("demo", "managed")]
        self.assertEqual(static["pipeline"], managed["pipeline"])
        self.assertNotIn("$lookup", json.dumps(static["pipeline"]))
        body, expected = c.sales_case(ledger, "test", "North")
        self.assertNotIn("territory", body["fields"])
        self.assertEqual(len(expected["rows"]), 90)
        self.assertEqual(len(expected["rows"][0]), len(body["fields"]))

    def test_overlapping_clients_and_redacted_output(self):
        together = Barrier(4, timeout=4)

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_POST(self):
                self.rfile.read(int(self.headers["Content-Length"]))
                together.wait()
                self.send_response(200)
                self.send_header("X-MLC-Cache", "HIT")
                self.send_header("X-Request-ID", "f" * 32 if self.headers["X-MLC-Token"] == "private-0"
                                 else "private-id")
                self.end_headers()
                self.wfile.write(b'{"fields":["name"],"rows":[["private-row"]]}')

        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        Thread(target=server.serve_forever, daemon=True).start()
        log = io.StringIO()
        jobs = [({"X-MLC-Token": f"private-{i}"}, {"source": "private-source"},
                 {"fields": ["name"], "rows": [["private-row"]]}, "HIT") for i in range(4)]
        with patch("capacity.http.client.HTTPSConnection", http.client.HTTPConnection), redirect_stdout(log):
            sample = c.run_wave("127.0.0.1:" + str(server.server_port), "static", "repeat", 1, jobs)
        self.assertNotIn("private", log.getvalue())
        self.assertEqual([s["outcome"] for s in sample], ["ok"] * 4)
        self.assertEqual([s["request_id"] for s in sample], ["f" * 32, None, None, None])
        wave = json.loads(log.getvalue())
        self.assertEqual(len(wave["samples"]), 4)
        self.assertGreater(wave["overlap_ms"], 0)

    def test_wave_rejects_successful_requests_without_a_shared_interval(self):
        body = {"fields": ["name"], "rows": []}
        jobs = [({}, body, body, None)] * 4
        # A barrier can release all workers but the scheduler may still serialize them.
        with (patch("capacity.ThreadPoolExecutor") as pool, patch("capacity.Barrier"),
              patch("capacity.http.client.HTTPSConnection") as client,
              patch("capacity.perf_counter_ns", side_effect=range(8)), redirect_stdout(io.StringIO()) as log):
            pool.return_value.__enter__.return_value.map = map
            response = client.return_value.getresponse.return_value
            response.status = 200
            response.getheader.side_effect = lambda name, default=None: default
            response.read.return_value = json.dumps(body).encode()
            with self.assertRaisesRegex(RuntimeError, "overlap"):
                c.run_wave("fixture", "static", "first", 1, jobs)
        wave = json.loads(log.getvalue().splitlines()[0])
        self.assertEqual(wave["overlap_ms"], 0)
        self.assertEqual([s["outcome"] for s in wave["samples"]], ["ok"] * 4)

    def test_failed_checks_still_revoke_and_check_each_reader(self):
        grants = [dict(datasetId=DATASET, fields=["orders"])]
        issued = [{"token": {"id": x * 32}, "secret": "reader-" + x} for x in "ab"]
        with patch("capacity.request", side_effect=[*issued, None, None, None, None]) as request:
            with self.assertRaisesRegex(RuntimeError, "test failed"), ExitStack() as cleanup:
                for _ in range(2):
                    c.issue(cleanup, "gateway", {}, "report", {}, grants)
                raise RuntimeError("test failed")
        for i, reader in enumerate(reversed(issued)):
            delete, verify = request.call_args_list[2 + 2 * i:4 + 2 * i]
            self.assertEqual(delete.args, ("gateway", "DELETE", c.ADMIN + "tokens/" + reader["token"]["id"],
                                           {}, None, 204))
            self.assertEqual(verify.args, ("report", "GET", "/api/v1/connections",
                                           {"X-MLC-Token": reader["secret"]}, None, 401))

    def test_slow_or_failed_readers_fail_the_run(self):
        for observed in (dict(ms=2001, outcome="ok", cache="HIT"), dict(ms=41, outcome="timeout", cache=None)):
            # An individual response is never dropped from the wave to improve latency.
            with patch("capacity.run_wave", return_value=[observed] * 4), redirect_stdout(io.StringIO()):
                passed = c.regional_run("sandbox", {"static": "a", "managed": "b"}, [{}] * 4)
                self.assertFalse(passed)

    def test_burst_needs_a_healthy_post_burst_read(self):
        ok = dict(ms=1, outcome="ok", cache=None)
        rejected = dict(ms=1, outcome="rejected", cache=None)
        with patch("capacity.request", return_value={"status": "ready"}), redirect_stdout(io.StringIO()):
            for trial, passed in (([ok], True), ([rejected], False), ([dict(ok, ms=6000)], False)):
                with patch("capacity.run_wave", side_effect=[[ok] * 8 + [rejected] * 4, trial]):
                    self.assertEqual(c.recovery_run("rehearsal", {}, {}), passed)
