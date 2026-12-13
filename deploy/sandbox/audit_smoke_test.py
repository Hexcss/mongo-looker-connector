"""Offline checks for the redacted sandbox audit verifier."""
import unittest

from audit_smoke import events, successful


class AuditSmokeTest(unittest.TestCase):
    def setUp(self):
        self.publish = dict(time="2026-07-01T10:00:00Z", actorId="agent", action="mcp.publish",
                            resourceId="orders", revision="v1", outcome="success", requestId="a" * 32)
        self.revoke = dict(self.publish, time="2026-07-01T10:01:00Z", actorId="operator",
                           action="mcp.revoke", resourceId="agent", requestId="b" * 32)

    def test_scoped_success(self):
        history = events({"retentionDays": 10, "events": [self.revoke, self.publish]})
        self.assertEqual(successful(history, "agent", "mcp.publish", "orders", "v1"), [self.publish])
        self.assertEqual(successful(history, "operator", "mcp.revoke", "agent"), [self.revoke])
        for change in ({"actorId": "operator"}, {"resourceId": "other"}, {"revision": "v2"},
                       {"outcome": "failure"}, {"action": "mcp.draft"}):
            with self.assertRaises(RuntimeError):
                successful([dict(self.publish, **change)], "agent", "mcp.publish", "orders", "v1")

    def test_rejects_leaks_and_bad_metadata(self):
        for rows in ([dict(self.publish, revision="private")], [dict(self.publish, pipeline="private")],
                     [dict(self.publish, requestId="bad")], [self.publish, self.revoke]):
            with self.assertRaises(RuntimeError) as caught:
                events({"retentionDays": 90, "events": rows}, "private")
            self.assertNotIn("private", str(caught.exception))
