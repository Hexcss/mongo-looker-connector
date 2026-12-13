"""Exercise the sales viewer gate with synthetic observations only."""
from copy import deepcopy
from unittest import TestCase

import viewer_check as viewer


class ViewerTests(TestCase):
    def setUp(self):
        self.samples = []
        for wave in range(9):
            rows = []
            for tab in range(4):
                region = None if wave == 0 else viewer.REGIONS[(wave - 1 + tab) % 4]
                rows.append([tab, region, tab, 1000 + tab, 1100 + tab, *viewer.expected(region)])
            self.samples.append(rows)

    def test_exact_cents_and_timings(self):
        self.assertEqual(self.samples[0][0][5:7], [10000, 152401536])
        self.assertEqual(self.samples[1][0][5:7], [2502, 38129926])
        result = viewer.check(self.samples)
        self.assertEqual(result["repeat"]["n"], 28)
        self.assertEqual(result["first"]["visible_ms"], {"median": 1001.5, "p95": 1003})
        self.assertEqual(result["load"]["capture_ms"]["p95"], 1103)

    def test_incomplete_or_stale(self):
        for index, wrong in ((0, 1), (0, False), (1, "West"), (2, 101), (3, None),
                             (3, 0), (3, 3), (3, 1250), (4, None), (6, 38129925),
                             (7, 0), (10, 0), (15, 0)):
            samples = deepcopy(self.samples)
            samples[1][0][index] = wrong
            with self.subTest(index=index), self.assertRaises(ValueError):
                viewer.check(samples)
        for incomplete in (self.samples[:-1], [self.samples[0][:-1], *self.samples[1:]]):
            with self.assertRaises(ValueError):
                viewer.check(incomplete)

    def test_timeouts_and_p95(self):
        self.samples[1][2][3:5] = [6500, 6700]  # first wave is reported separately
        self.samples[2][0][3:5] = [5001, 5200]
        self.assertTrue(viewer.check(self.samples)["passed"])
        self.samples[2][1][3:5] = [5001, 5200]
        self.assertFalse(viewer.check(self.samples)["passed"])
        self.samples[0][0][3:5] = [30001, 30500]
        self.assertFalse(viewer.check(self.samples)["load"]["passed"])
        self.samples[1][2][3:5] = [35001, 35003]
        self.assertFalse(viewer.check(self.samples)["first"]["passed"])
