"""Checks use isolated HTTP listeners and synthetic backup metadata."""
import io
import json
import os
from contextlib import redirect_stdout, redirect_stderr
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
import tempfile
import threading
import time
import unittest

import health


class HealthTest(unittest.TestCase):
    def setUp(self):
        self.args = []
        self.endpoints = {
            'console': {'/': 200, '/api/v1/connections': 404, '/mcp': 404},
            'reporting': {'/': 404, '/api/v1/admin/me': 404, '/session/login': 404,
                          '/api/v1/connections': 401, '/mcp': 405},
            'gateway': {'/ready': 200, '/version': 200},
        }
        self.payload = {'/ready': {'status': 'ready'},
                        '/version': {'version': (Path(__file__).resolve().parents[2] / 'VERSION').read_text().strip()}}
        self.seen = set()
        test = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                test.seen.add((self.server.role, self.path))
                self.send_response(test.endpoints[self.server.role].get(self.path, 500))
                self.end_headers()
                self.wfile.write(json.dumps(test.payload.get(self.path, 'private response')).encode())

            def log_message(self, *args):
                pass

        for role in self.endpoints:
            server = HTTPServer(('127.0.0.1', 0), Handler)
            server.role = role
            self.args.extend(['--' + role + '-port', str(server.server_port)])
            threading.Thread(target=server.serve_forever, args=(.01,), daemon=True).start()
            self.addCleanup(server.server_close)
            self.addCleanup(server.shutdown)

    def check(self, expected, *args):
        buf = io.StringIO()
        with redirect_stdout(buf), redirect_stderr(buf):
            self.assertEqual(health.main([*self.args, *args]), expected)
        self.assertNotIn('private response', buf.getvalue())

    def test_listener_separation_and_catalog_health(self):
        self.check(0)
        self.assertEqual(self.seen, {(role, path) for role, paths in self.endpoints.items() for path in paths})
        for role, path, status in [('console', '/api/v1/connections', 401),
                                   ('reporting', '/api/v1/admin/me', 200),
                                   ('gateway', '/ready', 503)]:
            old = self.endpoints[role][path]
            self.endpoints[role][path] = status
            self.check(1)
            self.endpoints[role][path] = old
        self.payload['/version'] = {'version': 'private response'}
        self.check(1)

    def test_snapshot_must_be_complete_and_recent(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'snapshot.json'
            args = ['--snapshot', str(path), '--max-age-hours', '24']
            self.check(1, *args)
            path.write_text('{}')
            self.check(1, *args)
            path.write_text(json.dumps({'sha256': 'a' * 64, 'files': {'installation.json': 'b' * 64}}))
            self.check(0, *args)
            for hours in (-25, 1):
                when = time.time() + hours * 3600
                os.utime(path, (when, when))
                self.check(1, *args)
