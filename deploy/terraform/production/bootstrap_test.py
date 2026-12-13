"""Offline checks for production owner bootstrap and recovery."""
import hashlib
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
PRIMARY = {
    "id": hashlib.sha256(METADATA["operator"].encode()).hexdigest(),
    "email": METADATA["operator"], "role": "owner", "primary": True,
    "revision": "current", "disabled": False, "mustChangePassword": False,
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
        bootstrap.issue_owner_password(METADATA, self.password)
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
                       dict(METADATA, operator="group:staff@example.org"),
                       dict(METADATA, project="wrong-project"), dict(METADATA, proof="other@example.org")]:
            with self.assertRaises(ValueError):
                bootstrap.issue_owner_password(config, self.password)
        self.gcloud.assert_not_called()
        self.assertFalse(self.password.exists())

    def test_refuse_existing_file_before_creating_credentials(self):
        self.password.write_text("unchanged")
        with self.assertRaises(FileExistsError):
            bootstrap.issue_owner_password(METADATA, self.password)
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

    def recover(self, users, reset_status=200, expected_error=None):
        reset = Mock()
        self.connect.side_effect = [self.iam, self.gateway, reset]
        self.gateway.getresponse.return_value.status = 200
        self.gateway.getresponse.return_value.read.return_value = json.dumps({"users": users}).encode()
        reset.getresponse.return_value.status = reset_status
        reset.getresponse.return_value.read.return_value = json.dumps({
            "user": dict(PRIMARY, revision="updated", mustChangePassword=True),
            "temporaryPassword": "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
        }).encode()
        args = ["--recover-owner", "--password-file", str(self.password)]
        with patch("sys.stdin", io.StringIO(json.dumps(METADATA))), \
                patch("sys.stderr", new_callable=io.StringIO) as err, \
                patch("sys.stdout", new_callable=io.StringIO) as out:
            if expected_error:
                with self.assertRaises(SystemExit) as failure:
                    bootstrap.main(args)
                self.assertEqual(failure.exception.code, 1)
                self.assertIn(expected_error, err.getvalue())
                self.assertIn("Remove bootstrap_operator", err.getvalue())
                self.assertFalse(self.password.exists())
            else:
                bootstrap.main(args)
                self.assertIn("Remove bootstrap_operator", out.getvalue())
        for value in (PRIMARY["email"], PRIMARY["id"], "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "Bearer identity"):
            self.assertNotIn(value, out.getvalue() + err.getvalue())
        return reset

    def test_explicit_recovery_uses_the_primary_owner_revision(self):
        other = dict(PRIMARY, id="f" * 64, email="other@example.org", primary=False)
        reset = self.recover([other, PRIMARY])
        self.assertEqual(self.password.read_text(), "ABCDEFGHIJKLMNOPQRSTUVWXYZ\n")
        self.assertEqual(self.password.stat().st_mode & 0o777, 0o600)
        self.assertEqual(self.gateway.request.call_args.args, ("GET", "/api/v1/admin/users"))
        self.assertIsNone(self.gateway.request.call_args.kwargs.get("body"))
        self.assertEqual(reset.request.call_args.args,
                         ("POST", "/api/v1/admin/users/" + PRIMARY["id"] + "/reset-password"))
        self.assertEqual(json.loads(reset.request.call_args.kwargs["body"]), {"revision": "current"})
        for index, conn in enumerate([self.gateway, reset], start=1):
            self.assertEqual(self.connect.call_args_list[index].args[0], METADATA["gateway"][8:])
            headers = conn.request.call_args.kwargs["headers"]
            self.assertEqual(headers["X-Serverless-Authorization"], "Bearer identity")
            self.assertEqual(headers["X-MLC-Admin-Assertion"], "proof")

    def test_recovery_refuses_ambiguous_or_mismatched_target(self):
        for members in ([], [PRIMARY, PRIMARY], [dict(PRIMARY, primary=False)],
                        [dict(PRIMARY, disabled=True)], [dict(PRIMARY, role="editor")],
                        [{k: v for k, v in PRIMARY.items() if k != "email"}],
                        [dict(PRIMARY, email="different@example.org")],
                        [dict(PRIMARY, id="f" * 64)], [dict(PRIMARY, revision="")]):
            with self.subTest(members=members):
                self.gcloud.side_effect = ["identity", "access"]
                reset = self.recover(members, expected_error="primary owner")
                reset.request.assert_not_called()

    def test_conflicting_reset_fails_without_retry(self):
        reset = self.recover([PRIMARY], reset_status=409, expected_error="Gateway returned HTTP 409")
        self.assertEqual(reset.request.call_count, 1)

    def test_interrupted_recovery_warns_to_close_grants(self):
        self.gcloud.side_effect = KeyboardInterrupt
        self.recover([PRIMARY], expected_error="Interrupted")
        self.connect.assert_not_called()

    def test_recovery_never_follows_existing_symlink(self):
        self.password.symlink_to(self.password.with_name("missing"))
        with patch("sys.stdin", io.StringIO(json.dumps(METADATA))), \
                patch("sys.stderr", new_callable=io.StringIO) as err:
            with self.assertRaises(SystemExit):
                bootstrap.main(["--recover-owner", "--password-file", str(self.password)])
        self.assertIn("already exists", err.getvalue())
        self.assertTrue(self.password.is_symlink())
        self.assertFalse(self.password.exists())
        self.gcloud.assert_not_called()
