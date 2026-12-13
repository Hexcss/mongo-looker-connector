"""Refuse to send a rehearsal burst if Terraform's target or caps changed."""
import unittest

from capacity_auth import check_limits
from rehearsal import DrillError


class BurstLimitsTest(unittest.TestCase):
    def test_refuse_autoscaling_or_unknown_concurrency(self):
        template = {"metadata": {"annotations": {"autoscaling.knative.dev/maxScale": "1"}},
                    "spec": {"containerConcurrency": 4}}
        check_limits(template)
        for override in ({"metadata": {}}, {"metadata": {"annotations": {"autoscaling.knative.dev/maxScale": "2"}}},
                         {"spec": {"containerConcurrency": 7}}, {"spec": {}}):
            with self.assertRaises(DrillError):
                check_limits({**template, **override})
