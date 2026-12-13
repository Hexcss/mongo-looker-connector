"""Offline checks for what counts as provider evidence."""
from contextlib import redirect_stdout
from io import StringIO
import json
import subprocess
import sys
import unittest

import check


class EvidenceTest(unittest.TestCase):
    def setUp(self):
        self.plan = dict(documentsExamined=2, keysExamined=0, indexesUsed=["amount_1"], rowLimit=50)

    def test_missing_counter_is_distinct_from_zero(self):
        with redirect_stdout(StringIO()) as output:
            check.record_plan("scan", self.plan)
            check.record_plan("scan", dict(self.plan, keysExamined=None, indexesUsed=None))
        zero, missing = [json.loads(row) for row in output.getvalue().splitlines()]
        self.assertEqual(zero["keysExamined"], 0)
        self.assertIsNone(missing["keysExamined"])
        self.assertIsNone(missing["indexesUsed"])

    def test_reject_incomplete_indexed_join_evidence(self):
        with redirect_stdout(StringIO()):
            for bad in (dict(indexesUsed=[]), dict(indexesUsed=None), dict(indexesUsed=[None]),
                        dict(rowLimit=51), dict(documentsExamined=None), dict(documentsExamined=0),
                        dict(keysExamined=-1), dict(keysExamined=False)):
                with self.subTest(bad=bad), self.assertRaises(RuntimeError):
                    check.record_plan("indexed_join", {**self.plan, **bad})

    def test_require_the_orders_amount_index_even_if_the_lookup_used_an_index(self):
        firestore = "**/orders (amount ASC)@[id = CAE]"
        with redirect_stdout(StringIO()):
            for indexes in (["amount_1", "_id_"], [firestore], ["_id_", firestore]):
                check.record_plan("indexed_join", dict(self.plan, indexesUsed=indexes))
            for indexes in (["_id_"], ["amount_10"], ["**/bench_orders (amount ASC)@[id = CAE]"],
                            ["**/orders (amount DESC)@[id = CAE]"], ["**/orders (amountOther ASC)"]):
                with self.subTest(indexes=indexes), self.assertRaises(RuntimeError):
                    check.record_plan("indexed_join", dict(self.plan, indexesUsed=indexes))

    def test_explain_evidence_uses_only_known_fields(self):
        with redirect_stdout(StringIO()) as output:
            check.record_plan("indexed_join", dict(self.plan, providerDetails="hidden result"))
        self.assertNotIn("hidden result", output.getvalue())

    def test_mismatch_does_not_log_provider_data(self):
        with self.assertRaisesRegex(RuntimeError, "Region filter") as err:
            check.expect({"rows": [["private"]]}, {"rows": []}, "Region filter")
        self.assertNotIn("private", str(err.exception))

    def test_numeric_zero_is_not_a_boolean(self):
        with self.assertRaises(RuntimeError):
            check.expect({"rows": [[False]]}, {"rows": [[0]]}, "Result type")

    def test_interactive_orders_requires_a_terminal_before_starting_any_stack(self):
        run = subprocess.run([sys.executable, "-B", check.__file__, "first-chart", "missing.tar.gz", "--interactive"],
                             input="", text=True, capture_output=True, timeout=10)
        self.assertNotEqual(run.returncode, 0)
        self.assertIn("terminal", run.stderr)
        self.assertNotIn("Traceback", run.stderr)


if __name__ == "__main__":
    unittest.main()
