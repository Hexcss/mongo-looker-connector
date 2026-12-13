"""Offline checks for production owner bootstrap."""
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch, Mock

import bootstrap


METADATA = {
    "project": "test-project",
    "operator": "owner@example.org",
    "gateway": "https://my-prod-gateway-123456789012.europe-west1.run.app",
    "proof": "my-prod-proof@test-project.iam.gserviceaccount.com",
    "audience": "https://mlc-admin.invalid/projects/test-project/locations/europe-west1/services/my-prod-gateway",
}


class BootstrapTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.password = Path(tmp.name) / "password"
        self.gcloud = self.enterContext(patch("bootstrap.subprocess.check_output", side_effect=["identity", "access"]))
        self.iam, self.gateway = Mock(), Mock()
        self.connect = self.enterContext(patch("bootstrap.http.client.HTTPSConnection", side_effect=[self.iam, self.gateway]))
        self.iam.getresponse.return_value.status = 200
        self.iam.getresponse.return_value.read.return_value = b'{"token":"proof"}'
        self.gateway.getresponse.return_value.status = 201
        self.gateway.getresponse.return_value.read.return_value = b'{"temporaryPassword":"abcdefghijklmnopqrstuvwxyz"}'

    def test_scoped_proof_and_private_password(self):
        bootstrap.create_owner(METADATA, self.password)
        self.assertEqual(self.password.read_text(), "abcdefghijklmnopqrstuvwxyz\n")
        self.assertEqual(self.password.stat().st_mode & 0o777, 0o600)
        for command in self.gcloud.call_args_list:
            self.assertIn("--project=test-project", command.args[0])
            self.assertIn("--account=owner@example.org", command.args[0])
        self.assertEqual(self.connect.call_args_list[0].args[0], "iamcredentials.googleapis.com")
        self.assertEqual(self.iam.request.call_args.args,
                         ("POST", "/v1/projects/-/serviceAccounts/" + METADATA["proof"] + ":generateIdToken"))
        self.assertEqual(json.loads(self.iam.request.call_args.kwargs["body"]),
                         {"audience": METADATA["audience"], "includeEmail": True})
        self.assertEqual(self.iam.request.call_args.kwargs["headers"]["Authorization"], "Bearer access")
        self.assertEqual(self.connect.call_args_list[1].args[0], METADATA["gateway"][8:])
        self.assertEqual(self.gateway.request.call_args.args, ("POST", "/api/v1/admin/bootstrap-owner"))
        headers = self.gateway.request.call_args.kwargs["headers"]
        self.assertEqual(headers["X-Serverless-Authorization"], "Bearer identity")
        self.assertEqual(headers["X-MLC-Admin-Assertion"], "proof")
        self.assertEqual(json.loads(self.gateway.request.call_args.kwargs["body"]), {"email": METADATA["operator"]})

    def test_reject_invalid_configuration_before_auth(self):
        for config in [None, dict(METADATA, gateway="https://invalid.example.org"),
                       dict(METADATA, project="wrong-project"), dict(METADATA, proof="other@example.org")]:
            with self.assertRaises(ValueError):
                bootstrap.create_owner(config, self.password)
        self.gcloud.assert_not_called()
        self.assertFalse(self.password.exists())

    def test_refuse_existing_file_before_creating_credentials(self):
        self.password.write_text("unchanged")
        with self.assertRaises(FileExistsError):
            bootstrap.create_owner(METADATA, self.password)
        self.assertEqual(self.password.read_text(), "unchanged")
        self.connect.assert_not_called()

    def test_conflict_leaves_no_password_and_does_not_log_credentials(self):
        self.gateway.getresponse.return_value.status = 409
        with patch("sys.stdin", io.StringIO(json.dumps(METADATA))), patch("sys.stderr", new_callable=io.StringIO) as err:
            with self.assertRaises(SystemExit):
                bootstrap.main(["--password-file", str(self.password)])
        self.assertIn("409", err.getvalue())
        self.assertNotIn("abcdefghijklmnopqrstuvwxyz", err.getvalue())
        self.assertFalse(self.password.exists())
