"""Offline release checks for alert delivery and request correlation."""
import base64
from datetime import datetime, timezone
import json
from unittest import TestCase
from unittest.mock import patch

import operations_smoke as ops


def evidence():
    return ["catalog_unavailable HTTP 503, request " + "a" * 32,
            "catalog_ready HTTP 200, request " + "b" * 32,
            "source_ready HTTP 200, request " + "0" * 32,
            "source_unavailable HTTP 503, request " + "c" * 32,
            "source_ready HTTP 200, request " + "d" * 32]


def logs():
    return [{"timestamp": f"2026-04-04T12:00:0{i}Z", "jsonPayload": {
        "request_id": key * 32, "route": ops.ROUTES[component], "status": 503 if i % 2 == 0 else 200,
        **({"error_code": component + "_unavailable"} if i % 2 == 0 else {})
    }} for i, (key, component) in enumerate(zip("abcd", ["catalog", "catalog", "source", "source"]))]


def message(name, stamp, service=ops.DRILL, encoded=True):
    data = json.dumps({"incident": {"policy_name": "mlc-sandbox / " + name,
                                  "started_at": int(stamp), "state": "open",
                                  "resource": {"labels": {"service_name": service}}}})
    return {"message": {"data": base64.b64encode(data.encode()).decode() if encoded else data}}


class OperationsSmokeTest(TestCase):
    def test_exact_rehearsal_requests_and_recovery(self):
        probes = ops.probes(evidence())
        self.assertEqual(probes["source_ready"], "d" * 32)
        self.assertEqual(set(ops.correlate(logs(), probes)), {"catalog", "source"})
        bad = logs()
        bad[1]["timestamp"] = "2026-04-04T11:59:59Z"
        self.assertNotIn("catalog", ops.correlate(bad, probes))
        bad[2]["jsonPayload"]["error_code"] = "catalog_unavailable"
        self.assertNotIn("source", ops.correlate(bad, probes))
        with self.assertRaises(ops.CheckFailed):
            ops.probes(evidence()[:-1])
        with self.assertRaises(ops.CheckFailed):
            ops.probes([evidence()[0].replace("a" * 32, "arbitrary input"), *evidence()[1:]])

    def test_only_matching_fresh_notifications(self):
        failures = ops.correlate(logs(), ops.probes(evidence()))
        when = failures["catalog"]
        wrong = [message("source", when - 3600), message("catalog", when, "unrelated"),
                 message("errors", when), {"message": {"data": "private text"}}]
        self.assertEqual(ops.notifications(wrong, failures), set())
        ok = [message("source", when + 4), message("catalog", when + 3, encoded=False)]
        self.assertEqual(ops.notifications(wrong + ok, failures), {"catalog", "source"})

    def test_gcloud_urlsafe_notification(self):
        failures = ops.correlate(logs(), ops.probes(evidence()))
        payload = message("catalog", failures["catalog"], encoded=False)["message"]["data"]
        # The URL-safe alphabet used by gcloud differs from the REST response.
        encoded = base64.urlsafe_b64encode(('{"extra":"??????",' + payload[1:]).encode()).decode()
        self.assertIn("_", encoded)
        self.assertEqual(ops.notifications([{"message": {"data": encoded}}], failures), {"catalog"})

    def test_existing_incident_needs_a_fresh_publication(self):
        failures = ops.correlate(logs(), ops.probes(evidence()))
        when = failures["catalog"]
        event = message("catalog", when - 900)
        for offset, expected in [(-900, set()), (30, {"catalog"}), (901, set())]:
            event["message"]["publishTime"] = datetime.fromtimestamp(when + offset, timezone.utc).isoformat()
            self.assertEqual(ops.notifications([event], failures), expected)
        event["message"]["publishTime"] = "invalid"
        self.assertEqual(ops.notifications([event], failures), set())

    def test_pull_never_acknowledges_and_retries_partial_delivery(self):
        job = {"state": "ENABLED", "status": {}, "lastAttemptTime": datetime.now(timezone.utc).isoformat(),
               "httpTarget": {"uri": "https://mlc-sandbox-fixture.run.app/ready", "httpMethod": "GET"}}
        when = ops.correlate(logs(), ops.probes(evidence()))["catalog"]
        pending = iter(["catalog", "source"])

        def cloud(*args):
            if args[:2] == ("logging", "read"):
                if ops.DRILL in args[2]:
                    return logs()
                return [{"timestamp": job["lastAttemptTime"]}]
            if args[:3] == ("scheduler", "jobs", "describe"):
                self.assertEqual(args[3], "mlc-sandbox-readiness")
                return job
            self.assertEqual(args[:4], ("pubsub", "subscriptions", "pull", "mlc-sandbox-incidents"))
            self.assertIn("--no-auto-ack", args)
            self.assertNotIn("--auto-ack", args)
            return [message(next(pending), when + 10)]

        with patch("operations_smoke.time.sleep") as sleep, patch("builtins.print"):
            ops.verify(cloud, "europe-west1", ops.probes(evidence()), 30)
            self.assertTrue(sleep.called)
        job["status"]["code"] = 7
        self.assertFalse(ops.scheduler_ok(cloud, "europe-west1"))
