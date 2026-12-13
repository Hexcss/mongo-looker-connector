import unittest
from unittest.mock import Mock, call

from reviewed_grants import reviewed_grants


class GrantTest(unittest.TestCase):
    def test_scopes_are_copied_and_share_one_snapshot_per_resource(self):
        fetch = Mock(side_effect=lambda path: {path: [{"id": "test", "grantRevision": path + "-v1"}]})
        source = {"connectionId": "test", "database": "db", "collection": "orders"}
        view = {"datasetId": "test", "fields": ["amount"]}
        result = reviewed_grants([source, view, source], fetch)
        self.assertEqual(fetch.call_args_list, [call("connections"), call("datasets")])
        self.assertEqual(result, [dict(source, grantRevision="connections-v1"),
                                  dict(view, grantRevision="datasets-v1"), dict(source, grantRevision="connections-v1")])
        self.assertNotIn("grantRevision", source)
        self.assertNotIn("grantRevision", view)

    def test_unavailable_definitions_fail_closed(self):
        for items in ([], [{"id": "test"}], [{"id": "test", "grantRevision": ""}]):
            with self.assertRaises(RuntimeError):
                reviewed_grants([{"datasetId": "test"}], lambda _: {"datasets": items})
