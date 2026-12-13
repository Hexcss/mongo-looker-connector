"""Loopback integration checks with a fake Cloud Run upstream; requires no Google credentials."""
import base64
import http.client
import json
import threading
import time
import unittest
from unittest.mock import MagicMock, patch

import console


class ConsoleSessionTest(unittest.TestCase):
    def setUp(self):
        payload = base64.urlsafe_b64encode(json.dumps({"exp": int(time.time()) + 3600}).encode()).decode()
        self.proof = "header." + payload + ".signature"
        self.mint = MagicMock(return_value=(self.proof, self.proof))
        self.server = console.ConsoleServer("fixture.run.app", self.mint)
        thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)

    def local(self, path, method="GET", headers=None, body=None):
        conn = http.client.HTTPConnection(*self.server.server_address, timeout=3)
        try:
            conn.request(method, path, body, {"Host": self.server.host, **(headers or {})})
            response = conn.getresponse()
            response.read()
            return response
        finally:
            conn.close()

    def test_iam_private_portal(self):
        self.server.hosted = True
        self.mint.return_value = (self.proof,)
        entry = self.server.entry_path
        opened = self.local(entry)
        self.assertEqual(opened.getheader("Location"), "/")
        self.assertEqual(self.local(entry).status, 403)
        local = opened.getheader("Set-Cookie").split(";")[0]
        portal = "__Host-mlc-session=" + "a" * 43
        headers = {"Cookie": local + "; " + portal + "; extra=ignored",
                   "Authorization": "ignored", "X-MLC-Admin-Assertion": "ignored",
                   "Origin": "http://" + self.server.host}
        with patch.object(console.http.client, "HTTPSConnection") as remote:
            conn = remote.return_value
            response = conn.getresponse.return_value
            response.status = 204
            response.read.return_value = b""
            upstream = {"Set-Cookie": portal + "; Path=/; Secure; HttpOnly; SameSite=Strict"}
            response.getheader.side_effect = upstream.get
            self.assertEqual(self.local("/session/redeem", "POST", {**headers, "Origin": "null"}, "a"*43).status, 403)
            for path in ("/mcp", "/health", "/api/v1/connections", "/?bad=1"):
                self.assertEqual(self.local(path, headers=headers).status, 404)
            conn.request.assert_not_called()
            res = self.local("/session/redeem", "POST", headers, "a"*43)
            self.assertEqual(res.status, 204)
            self.assertEqual(res.getheader("Set-Cookie"), upstream["Set-Cookie"])
            forwarded = conn.request.call_args.kwargs["headers"]
            self.assertEqual(forwarded, {"Origin": "https://fixture.run.app", "Cookie": portal,
                                        "X-Serverless-Authorization": "Bearer " + self.proof})
            response.status = 303
            upstream["Location"] = "https://other.invalid/"
            self.assertEqual(self.local("/session/logout", "POST", headers).status, 502)
            upstream["Location"] = "/"
            self.assertEqual(self.local("/session/logout", "POST", headers).status, 303)

    def test_canceled_browser_response_does_not_send_a_second_status(self):
        handler = object.__new__(console.ConsoleHandler)
        handler.server = self.server
        handler.command, handler.path = "GET", "/admin/"
        handler.headers = console.http.client.HTTPMessage()
        handler.headers["Host"] = self.server.host
        handler.headers["Cookie"] = self.server.cookie_name + "=" + self.server.cookie_value
        handler.send_response = MagicMock()
        handler.send_header = MagicMock()
        handler.end_headers = MagicMock()
        handler.send_error = MagicMock()
        handler.wfile = MagicMock()
        handler.wfile.write.side_effect = BrokenPipeError()
        with patch.object(console.http.client, "HTTPSConnection") as remote:
            result = remote.return_value.getresponse.return_value
            result.status, result.read.return_value = 200, b"{}"
            result.getheader.return_value = None
            handler.serve()
            handler.send_response.assert_called_once_with(200)
            handler.send_error.assert_not_called()
            remote.return_value.close.assert_called_once()

    def test_single_use_login_and_proxy_boundaries(self):
        self.assertEqual(self.server.server_address[0], "127.0.0.1")
        host, port = self.server.host.split(":")
        self.assertRegex(host, r"^[a-z0-9-]+\.localhost$")
        self.assertEqual(int(port), self.server.server_port)
        with console.ConsoleServer("fixture.run.app", self.mint) as other:
            self.assertNotEqual(host, other.host.split(":")[0])
        entry = self.server.entry_path
        for headers in ({"Host": "other.example.org"}, {"Origin": "https://other.example.org"},
                        {"Sec-Fetch-Site": "cross-site"}):
            self.assertEqual(self.local(entry, headers=headers).status, 403)
        response = self.local(entry)
        self.assertEqual(response.status, 303)
        self.assertEqual(response.getheader("Location"), "/admin/")
        cookie = response.getheader("Set-Cookie")
        self.assertIn("HttpOnly", cookie)
        self.assertIn("SameSite=Strict", cookie)
        self.assertNotIn("domain=", cookie.lower())
        self.assertEqual(self.local(entry).status, 403)
        self.assertEqual(self.local("/api/v1/admin/tokens").status, 403)

        session = {"Cookie": cookie.split(";")[0]}
        mutation = {**session, "Origin": "http://" + self.server.host,
                    "X-MLC-Request": "console", "Content-Type": "application/json"}
        for field, invalid in (("Origin", "null"), ("Sec-Fetch-Site", "same-site"),
                               ("Content-Type", "text/plain"), ("X-MLC-Request", "")):
            self.assertEqual(self.local("/api/v1/admin/tokens", "POST", {**mutation, field: invalid}, "{}").status, 403)
        self.assertEqual(self.local("/api/v1/admin/tokens", "POST", session, "{}").status, 403)
        self.assertEqual(self.local("/unlisted", headers=session).status, 404)
        self.assertEqual(self.local("/admin/other.woff2", headers=session).status, 404)
        self.mint.assert_not_called()

        with patch.object(console.http.client, "HTTPSConnection") as remote:
            conn = remote.return_value
            result = conn.getresponse.return_value
            result.status = 200
            result.getheader.return_value = None
            result.read.return_value = b"{}"
            res = self.local("/api/v1/admin/tokens", "POST", {
                **mutation, "Authorization": "local", "X-MLC-Token": "local", "X-MLC-Admin-Assertion": "local",
            }, "{}")
            self.assertEqual(res.status, 200)
            self.assertIsNone(res.getheader("Access-Control-Allow-Origin"))
            self.assertEqual(res.getheader("Cache-Control"), "no-store")
            conn.request.assert_called_once_with("POST", "/api/v1/admin/tokens", body=b"{}", headers={
                "Content-Type": "application/json", "X-MLC-Request": "console",
                "X-Serverless-Authorization": "Bearer " + self.proof, "X-MLC-Admin-Assertion": self.proof,
            })
            for method, path in (("GET", "datasets"), ("POST", "datasets"),
                                 ("PUT", "datasets/sales"), ("DELETE", "datasets/sales"),
                                 ("GET", "mcp"), ("PUT", "mcp"), ("GET", "mcp/tokens"), ("POST", "mcp/tokens"),
                                 ("PUT", "mcp/tokens/" + "a" * 32), ("DELETE", "mcp/tokens/" + "a" * 32)):
                endpoint = "/api/v1/admin/" + path
                self.assertEqual(self.local(endpoint, method, mutation, None if method == "GET" else "{}").status, 200)
                self.assertEqual(conn.request.call_args.args, (method, endpoint))
            for asset in ("/admin/mark.svg", "/admin/inter.woff2"):
                self.assertEqual(self.local(asset).status, 403)
                self.assertEqual(self.local(asset, headers=session).status, 200)
                self.assertEqual(conn.request.call_args.args, ("GET", asset))
            result.status = 302
            self.assertEqual(self.local("/admin/", headers=session).status, 502)
            self.mint.assert_called_once()
            self.server.refresh_at = 0
            self.assertEqual(self.local("/admin/", headers=session).status, 502)
            self.assertEqual(self.mint.call_count, 2)
            self.server.expires = 0
            self.assertEqual(self.local("/admin/", headers=session).status, 403)


class ContinuityRoutesTest(unittest.TestCase):
    def test_allowed_routes(self):
        token = "/api/v1/admin/tokens/" + "a" * 32
        for path in ("/api/v1/admin/impact", "/api/v1/admin/datasets/validate", token + "/rotate"):
            self.assertTrue(console.ROUTES["POST"].fullmatch(path))
        self.assertTrue(console.ROUTES["PUT"].fullmatch(token))
        self.assertFalse(console.ROUTES["POST"].fullmatch(token[:-1] + "/rotate"))


class OperationsTest(unittest.TestCase):
    def test_allowed_routes(self):
        for method, paths in (("GET", ["audit", "readiness"]), ("PUT", ["audit"]),
                              ("POST", ["connections/orders/test"])):
            for path in paths:
                self.assertTrue(console.ROUTES[method].fullmatch("/api/v1/admin/" + path))
        self.assertFalse(console.ROUTES["POST"].fullmatch("/api/v1/admin/connections/orders/other"))


if __name__ == "__main__":
    unittest.main()
