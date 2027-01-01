import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import gallery_smoke

HOST = "reports.example.org"
ORIGIN = "https://" + HOST
MANIFEST = {"urlFetchWhitelist": [ORIGIN + "/api/v1/"]}


def mapping(name=HOST, service="mlc-console", status="True"):
    return json.dumps({"metadata": {"name": name}, "spec": {"routeName": service},
                       "status": {"conditions": [{"type": "Ready", "status": status}]}})


@patch.dict(os.environ, PROJECT_ID="example-sandbox", OPERATOR_ACCOUNT="operator@example.org")
class GallerySmokeTest(unittest.TestCase):
    @patch("gallery_smoke.sandbox_clients")
    @patch("gallery_smoke.subprocess.run")
    def test_require_successful_review_of_the_same_export_before_issuing_credentials(self, run, clients):
        with tempfile.TemporaryDirectory() as folder:
            package = Path(folder)
            for name in ("Code.gs", "Installation.gs", "appsscript.json"):
                (package / name).write_text("initial")

            def replace_export(args, check):
                (package / "Code.gs").write_text("replaced")
                self.assertEqual((Path(args[-1]) / "Code.gs").read_text(), "initial")

            run.side_effect = replace_export
            files = gallery_smoke.reviewed_files(package, ORIGIN)
            self.assertEqual(files["Code.gs"], "initial")
            run.side_effect = subprocess.CalledProcessError(1, ["review.py"])
            with self.assertRaises(subprocess.CalledProcessError):
                gallery_smoke.verify(package, ORIGIN, HOST)
            clients.assert_not_called()

    @patch("gallery_smoke._gcloud")
    def test_require_exact_approved_api_before_checking_cloud(self, gcloud):
        for hostname in ["other.example.org", HOST + "/admin", HOST + ":443", "user@" + HOST]:
            with self.subTest(hostname=hostname), self.assertRaises(ValueError):
                gallery_smoke.reporting_origin(hostname, MANIFEST)
        with self.assertRaises(ValueError):
            gallery_smoke.reporting_origin(HOST, {"urlFetchWhitelist": [ORIGIN + "/"]})
        gcloud.assert_not_called()

    @patch("gallery_smoke._gcloud")
    def test_only_matching_ready_public_reporting_proxy(self, gcloud):
        for response in [mapping(name="other.example.org"), mapping(service="mlc-admin"),
                         mapping(service="mlc-sandbox"), mapping(status="False")]:
            gcloud.return_value = response
            with self.subTest(response=response), self.assertRaises(ValueError):
                gallery_smoke.reporting_origin(HOST, MANIFEST)
        gcloud.return_value = mapping()
        self.assertEqual(gallery_smoke.reporting_origin(HOST, MANIFEST), ORIGIN)
        self.assertEqual(gcloud.call_args.args[:2], ("example-sandbox", "operator@example.org"))
        self.assertIn("--domain=" + HOST, gcloud.call_args.args)
