#!/usr/bin/env python3
"""Time a disposable catalog loss through Code.gs over local HTTPS, without Google accounts."""
import argparse
from contextlib import ExitStack
from datetime import datetime, timedelta, timezone
import hashlib
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import ssl
import subprocess
import sys
import tempfile
import threading
import time
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

from selfhost_smoke import (CURRENT, GRANTS, HANDOFF, ROOT, ROWS, SELFHOST, Installation, docker,
                            fixture, request, reviewed_grants, start_seeded_source)


class ReportingProxy(BaseHTTPRequestHandler):
    """Keep the original HTTPS handoff while switching between disposable reporting listeners."""

    def log_message(self, *args):
        pass  # No request details in rehearsal logs.

    def do_GET(self):
        upstream = HTTPConnection('127.0.0.1', self.server.reporting, timeout=10)
        try:
            headers = {k: v for k, v in self.headers.items() if k.lower() in ('host', 'content-type', 'x-mlc-token')}
            body = self.rfile.read(int(self.headers.get('Content-Length', 0)))
            upstream.request(self.command, self.path, body, headers)
            reply = upstream.getresponse()
            data = reply.read()
            self.send_response(reply.status)
            for name in ('Content-Type', 'X-MLC-Dimension-Filters', 'X-MLC-Cache'):
                if reply.getheader(name):
                    self.send_header(name, reply.getheader(name))
            self.send_header('Content-Length', str(len(data)))
            self.end_headers()
            self.wfile.write(data)
        finally:
            upstream.close()

    do_POST = do_GET


def start_proxy(work, cleanup):
    cert, key = work / 'edge.crt', work / 'edge.key'
    subprocess.run(['openssl', 'req', '-new', '-x509', '-nodes', '-days', '1', '-newkey', 'rsa:2048',
                    '-subj', '/CN=localhost', '-addext', 'subjectAltName=IP:127.0.0.1',
                    '-keyout', key, '-out', cert], check=True, capture_output=True)
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(cert, key)
    proxy = cleanup.enter_context(ThreadingHTTPServer(('127.0.0.1', 0), ReportingProxy))
    proxy.socket = context.wrap_socket(proxy.socket, server_side=True)
    origin = f'https://127.0.0.1:{proxy.server_port}'
    cleanup.enter_context(patch.dict(HANDOFF, MLC_LOOKER_GATEWAY_ORIGIN=origin))
    threading.Thread(target=proxy.serve_forever, daemon=True).start()
    cleanup.callback(proxy.shutdown)
    return proxy, cert


def connector(stack, cert):
    grants = reviewed_grants([{'datasetId': 'revenue', 'fields': ['total']}], stack.admin)
    item = stack.admin('tokens', {'label': 'chart', 'grants': grants}, 201)
    config = parse_qs(urlsplit(stack.admin('workspace/looker/revenue')['url']).query)['connectorConfig'][0]
    # Run the checkout's Code.gs. Ignore ambient connector overrides and pass credentials only on stdin.
    subprocess.run(['node', ROOT / 'deploy/sandbox/workspace_connector.mjs'], check=True, timeout=60, text=True,
                   env={'NODE_EXTRA_CA_CERTS': str(cert), 'PATH': os.environ['PATH']},
                   input=json.dumps({'origin': HANDOFF['MLC_LOOKER_GATEWAY_ORIGIN'], 'key': item['secret'],
                                     'connectorConfig': config, 'expectedTotals': [row[1] for row in ROWS]}))
    return item


def tools(stack, agent, status):
    return request(stack.reporting, 'POST', '/mcp', {'jsonrpc': '2.0', 'id': 1, 'method': 'tools/list', 'params': {}},
                   expected=status, Authorization='Bearer ' + agent['secret'], Accept='application/json, text/event-stream',
                   **{'MCP-Protocol-Version': '2025-11-25'})


def probe(stack, marker, missing=False):
    result = subprocess.run([sys.executable, '-B', SELFHOST / 'health.py', *stack.ports,
                             '--snapshot', marker, '--max-age-hours', '1'], capture_output=True, text=True, timeout=60)
    if missing:
        assert result.returncode == 1 and 'backup completion or freshness' in result.stderr
    else:
        assert result.returncode == 0 and 'backup marker' in result.stdout


def empty(project):
    label = 'label=com.docker.compose.project=' + project
    assert not docker('ps', '-aq', '--filter', label)
    assert not docker('network', 'ls', '-q', '--filter', label)
    assert not docker('volume', 'ls', '-q', '--filter', label)
    assert not docker('volume', 'ls', '-q', '--filter', 'name=^' + project + '_metadata$')


def fresh(state, cleanup):
    # Check before registering the teardown callback. Never adopt an existing Compose installation.
    project = 'mlc-' + hashlib.sha256(os.fsencode(state)).hexdigest()[:12]
    empty(project)
    stack = Installation(state, cleanup)
    assert stack.project == project
    return stack


def verify_recovered(live, restored, chart, agent):
    restored.session = live.session
    restored.admin('me', expected=401)
    restored.login(live.password, 401)
    for token in (live.active, live.revoked, chart):
        restored.query(token, 401)
    tools(restored, agent, 404)
    restored.change_password('recovery-password')
    assert sorted((u['role'], u['disabled']) for u in restored.admin('users')['users']) == [('editor', True), ('owner', False)]
    assert not restored.admin('mcp')['enabled']
    key, = restored.admin('mcp/tokens')['tokens']
    assert key['id'] == agent['token']['id'] and key['revoked']
    restored.admin('mcp', {'enabled': True}, method='PUT')
    tools(restored, agent, 401)
    restored.admin('mcp', {'enabled': False}, method='PUT')
    assert restored.admin('connections')['connections'] == [live.connection]
    assert restored.admin('datasets')['datasets'] == [live.dataset]
    assert restored.admin('workspace/looker/revenue') == live.link
    reviewed = restored.issue('reviewed')
    restored.query(reviewed, 400, ['note'])
    assert restored.query(reviewed) == {'fields': GRANTS[0]['fields'], 'rows': ROWS}


def rehearse(archive):
    with tempfile.TemporaryDirectory(prefix='mlc-dr-') as name, ExitStack() as cleanup:
        work = Path(name)
        proxy, cert = start_proxy(work, cleanup)
        # Production sources require their own recovery plan. The fixture can be rebuilt from this seed.
        seed = work / 'source-seed'
        (work / 'cold').mkdir()
        (work / 'vault').mkdir()
        catalog, private = work / 'cold/catalog.tar.gz', work / 'vault/private'
        snapshot = ['--backup', catalog, '--state-backup', private]
        marker = private / 'snapshot.json'
        with tempfile.TemporaryDirectory(dir=work) as original, ExitStack() as lost:
            live = fresh(Path(original) / 'live', lost)
            proxy.reporting = live.reporting
            source, ca, uri = fixture(seed, lost)
            live.install(archive, source, ca, uri)
            live.verify(CURRENT)
            image = docker('inspect', '--format', '{{.Image}}', live.service('gateway'))
            live.run('rotate-key')
            live.verify(CURRENT)
            chart = connector(live, cert)
            live.admin('mcp', {'enabled': True}, method='PUT')
            expiry = datetime.now(timezone.utc) + timedelta(hours=1)
            agent = live.admin('mcp/tokens', {'label': 'agent', 'grants': reviewed_grants(GRANTS, live.admin),
                                              'expiresAt': expiry.isoformat()}, 201)
            assert tools(live, agent, 200)['result']['tools']
            before = time.monotonic()
            live.run('backup', *snapshot)
            backup = time.monotonic() - before
            probe(live, marker)
            live.publish('after-backup')
            assert {d['id'] for d in live.admin('datasets')['datasets']} == {'revenue', 'after-backup'}
            live.admin('tokens/' + live.active['token']['id'], {}, 204, 'DELETE')
            live.query(live.active, 401)
            assert live.query(chart, fields=['total'])['rows'] == [[row[1]] for row in ROWS]
            assert tools(live, agent, 200)['result']['tools']
            # Allocate fresh ports while the original listeners are still bound.
            restored = fresh(work / 'restored', cleanup)
            age = time.time() - catalog.stat().st_mtime
            outage = time.monotonic()
        # The source tmpfs, host state and Compose volume have all been destroyed.
        assert not live.state.exists() and not docker('ps', '-aq', '--filter', 'id=' + source)
        empty(live.project)
        empty(restored.project)
        print('PASS original catalog, host state and synthetic TLS source removed.', flush=True)
        age_at_restore = time.time() - catalog.stat().st_mtime
        start = time.monotonic()
        restored.run('restore', *snapshot, *restored.ports, '--archive', archive)
        services = time.monotonic()
        assert docker('inspect', '--format', '{{.Image}}', restored.service('gateway')) == image
        replacement = start_seeded_source(seed, cleanup)
        assert replacement != source
        restored.attach(replacement)
        proxy.reporting = restored.reporting
        probe(restored, marker)
        verify_recovered(live, restored, chart, agent)
        api = time.monotonic()
        connector(restored, cert)
        end = time.monotonic()
        probe(restored, work / 'missing' / 'snapshot.json', missing=True)
        probe(restored, marker)
        print('PASS one later publication omitted, retired access denied, fresh grants and backup alarm verified.')
    for project in (live.project, restored.project):
        empty(project)
    assert not docker('ps', '-aq', '--filter', 'id=' + replacement)
    timings = dict(backup_s=backup, archive_age_at_outage_s=age, archive_age_at_restore_s=age_at_restore,
                   restore_command_s=services - start, restore_to_api_s=api - start,
                   restore_to_connector_s=end - start, outage_to_connector_s=end - outage)
    print(json.dumps({'version': CURRENT, 'image': image, 'cleanup': True,
                      **{key: round(value, 3) for key, value in timings.items()}}))


if __name__ == '__main__':
    if not __debug__:
        raise SystemExit('Run with Python assertions enabled.')
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('archive', type=Path, help='Current Linux/amd64 release archive with adjacent trusted SHA256SUMS')
    os.umask(0o077)
    rehearse(parser.parse_args().archive.resolve())
