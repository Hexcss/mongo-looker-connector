"""Offline safeguards for the disposable Cloud Run drill."""
import io
import os
import unittest
from unittest.mock import patch, Mock

import rehearsal as drill


class RehearsalTest(unittest.TestCase):
    def setUp(self):
        self.target = drill.Target("example-project", "europe-west1",
                                   "europe-west1-docker.pkg.dev/example-project/mlc-sandbox/gateway@sha256:" + "a" * 64)
        self.service = {
            "metadata": {"name": drill.GATEWAY},
            "status": {"url": "https://mlc-rehearsal-gateway-123.europe-west1.run.app",
                       "latestReadyRevisionName": "ready", "latestCreatedRevisionName": "ready",
                       "traffic": [{"revisionName": "ready", "percent": 100}]},
            "spec": {"template": {"spec": {
                "serviceAccountName": "mlc-rehearsal-gateway@example-project.iam.gserviceaccount.com",
                "containers": [{"image": self.target.image, "env": [
                    {"name": "MLC_ADMIN_DATABASE", "value": "mlc-rehearsal"},
                    {"name": "MLC_ADMIN_PROJECT", "value": "example-project"},
                    {"name": "MLC_ADMIN_SECRET", "value": "mlc-rehearsal-secrets"},
                    {"name": "MLC_ADMIN_EMAIL", "value": self.target.email},
                    {"name": "MLC_ADMIN_AUDIENCE", "value": self.target.audience},
                    {"name": "MLC_HOSTED_LOGIN_ENABLED", "value": "true"},
                ]}],
            }}},
        }

    def test_outage_and_recovery_only_on_the_candidate(self):
        env = {"PROJECT_ID": self.target.project, "TF_VAR_region": self.target.region,
               "TF_VAR_image_uri": self.target.image, "OPERATOR_ACCOUNT": "operator@example.org"}
        previous = ("0.17.0", "0.16.1", "1.0.0-rc.1", "1.0.0-rc.2", "1.0.0-rc.3")
        for version in ("1.0.0-rc.4", *previous, "1.0.0-rc.5"):
            for command in ("check", "recover", "outage"):
                allowed = version == "1.0.0-rc.4" or (command == "check" and version in previous)
                with self.subTest(version=version, command=command), patch.dict(os.environ, env, EXPECTED_VERSION=version), \
                        patch("rehearsal._gcloud", side_effect=drill.DrillError("reached service check")) as cloud:
                    with self.assertRaisesRegex(drill.DrillError, "reached service check" if allowed else "Unexpected rehearsal"):
                        drill.run(command)
                    self.assertEqual(cloud.called, allowed)

    def test_refuse_wrong_catalog_or_target(self):
        self.target.service(self.service, drill.GATEWAY, False)
        with self.assertRaises(drill.DrillError):
            self.target.service(self.service, drill.GATEWAY, True)
        self.service["spec"]["template"]["spec"]["containers"][0]["env"][0]["value"] = "mlc-admin-metadata"
        with self.assertRaises(drill.DrillError):
            self.target.service(self.service, drill.GATEWAY, False)

    def test_refuse_unready_revision(self):
        self.service["status"]["traffic"][0]["revisionName"] = "old"
        with self.assertRaises(drill.DrillError):
            self.target.service(self.service, drill.GATEWAY, False)

    def test_outage_requires_both_the_designated_database_and_the_explicit_switch(self):
        env = self.service["spec"]["template"]["spec"]["containers"][0]["env"]
        env.append({"name": "MLC_REHEARSAL_CATALOG_OUTAGE", "value": "true"})
        with self.assertRaises(drill.DrillError):
            self.target.service(self.service, drill.GATEWAY, False)
        env[0]["value"] = "mlc-rehearsal-unavailable"
        self.target.service(self.service, drill.GATEWAY, True)
        env.pop()
        with self.assertRaises(drill.DrillError):
            self.target.service(self.service, drill.GATEWAY, True)

    def test_restore_cannot_replace_document_and_updates_the_retired_pin(self):
        prefix = "projects/example-project/secrets/mlc-rehearsal-secrets/versions/"
        fields = {"revision": {"stringValue": "one"}, "credentialVersion": {"stringValue": prefix + "3"}}
        request = Mock(side_effect=[
            ({"revision": "one"}, {}), ({"fields": fields}, {}), ({}, {}),
            ({"state": "DISABLED"}, {}), ({"fields": fields}, {}),
            ({"revision": "two"}, {}), ({"fields": {"credentialVersion": {"stringValue": prefix + "4"}}}, {}),
            ({}, {}),
        ])
        with patch("rehearsal.request", request), patch("rehearsal.probe") as probe, patch("rehearsal.report") as report, \
                patch("sys.stdout", new_callable=io.StringIO):
            drill.recover(self.target, "gateway", {}, {}, {}, "fixture-uid")
        calls = request.call_args_list
        self.assertEqual(calls[3].args[:3], ("secretmanager.googleapis.com", "POST", "/v1/" + prefix + "3:disable"))
        self.assertTrue(calls[4].args[2].endswith("?currentDocument.exists=false"))
        self.assertIn("/databases/mlc-rehearsal/documents/connections/id-rehearsal-", calls[4].args[2])
        self.assertEqual(calls[4].args[4], {"fields": fields})
        self.assertEqual(calls[5].args[4]["revision"], "one")
        self.assertEqual(calls[-1].args[4]["revision"], "two")
        self.assertEqual(probe.call_args_list[1].args[3], "source_unavailable")
        self.assertEqual(report.call_args_list[0].args[3], "demo")
        self.assertTrue(report.call_args_list[-1].args[3].startswith("rehearsal-"))

    def test_only_numeric_scratch_pins(self):
        for version in ["mlc-managed-connections/versions/1", "mlc-rehearsal-secrets/versions/latest",
                        "mlc-rehearsal-secrets/versions/1/../../other"]:
            with self.assertRaises(drill.DrillError):
                self.target.validate_pin("projects/example-project/secrets/" + version)
        self.target.validate_pin("projects/example-project/secrets/mlc-rehearsal-secrets/versions/2")

    def test_redact_failure_and_correlate_request_id(self):
        response = Mock(status=500)
        response.getheader.return_value = "b" * 32
        response.read.return_value = b'{"detail":"sensitive"}'
        with patch("rehearsal.http.client.HTTPSConnection") as conn:
            conn.return_value.getresponse.return_value = response
            with self.assertRaises(drill.DrillError) as err:
                drill.request("gateway", "GET", "/ready", {}, trace="readiness")
        self.assertIn("b" * 32, str(err.exception))
        self.assertNotIn("sensitive", str(err.exception))

    def test_report_revokes_after_failure(self):
        snapshot = {"connections": [{"id": "demo", "grantRevision": "v1"}]}
        request = Mock(side_effect=[(snapshot, {}), ({"secret": "secret", "token": {"id": "a" * 32}}, {}),
                                    drill.DrillError("query failed"), ({}, {})])
        with patch("rehearsal.request", request), patch("sys.stdout", new_callable=io.StringIO) as log:
            with self.assertRaises(drill.DrillError):
                drill.report("gateway", {}, {}, "demo")
        self.assertEqual(request.call_args.args[1:3], ("DELETE", "/api/v1/admin/tokens/" + "a" * 32))
        self.assertNotIn("secret", log.getvalue())


if __name__ == "__main__":
    unittest.main()
