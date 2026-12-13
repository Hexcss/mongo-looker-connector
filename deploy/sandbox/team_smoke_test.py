"""Private hosted login must use transport authentication and no operator assertion."""
import os
import unittest
from unittest.mock import patch

import team_smoke


class TeamSmokeTest(unittest.TestCase):
    def test_password_sign_in_through_private_service(self):
        class LoginReached(Exception):
            pass

        def request(host, method, path, headers, body=None, *args, **kwargs):
            self.assertEqual(host, "backend.run.app")
            if path == "/api/v1/admin/connections":
                return {"connections": [{"id": "demo", "grantRevision": "demo-v1"}]}
            if path == "/api/v1/admin/users":
                user = {"id": "test", "revision": "v1", "temporaryPasswordExpiresAt": "2027-01-02T10:00:00Z"}
                return {"users": [user]} if method == "GET" else {"user": user, "temporaryPassword": "fixture"}
            if path == "/api/v1/admin/tokens":
                return {"token": {"id": "test"}, "secret": "fixture"}
            return {"connections": ["demo"]}

        operator = {"X-Serverless-Authorization": "Bearer transport", "X-MLC-Admin-Assertion": "proof"}
        with patch.dict(os.environ, PROJECT_ID="mongo-looker-connector", OPERATOR_ACCOUNT="test"), \
                patch.object(team_smoke, "_gcloud", return_value="https://private.run.app") as cloud, \
                patch.object(team_smoke, "request", side_effect=request), \
                patch.object(team_smoke, "sandbox_clients", return_value=("backend.run.app", {}, operator)), \
                patch.object(team_smoke.client, "HTTPSConnection") as https:
            https.return_value.request.side_effect = LoginReached
            with self.assertRaises(LoginReached):
                team_smoke.verify()
            self.assertIn("mlc-admin", cloud.call_args.args)
            self.assertEqual(https.call_args.args[0], "private.run.app")
            headers = https.return_value.request.call_args.kwargs["headers"]
            self.assertEqual(headers["X-Serverless-Authorization"], "Bearer transport")
            self.assertNotIn("X-MLC-Admin-Assertion", headers)
