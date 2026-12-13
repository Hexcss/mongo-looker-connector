#!/usr/bin/env python3
"""Check split standalone services and optional backup freshness without credentials."""

from http.client import HTTPConnection, HTTPException
from pathlib import Path
import argparse
import json
import re
import sys
import time


def probe(port, path, status, expected=None):
    # Fixed local destination, no redirects, proxy environment or browser session.
    conn = HTTPConnection('127.0.0.1', port, timeout=4)
    try:
        conn.request('GET', path)
        response = conn.getresponse()
        if response.status != status:
            raise ValueError
        if expected is not None:
            data = json.loads(response.read(4096))
            if not isinstance(data, dict) or data.get(expected[0]) != expected[1]:
                raise ValueError
    finally:
        conn.close()


def check_snapshot(path, hours):
    # snapshot.json is written last, after a successful backup and restart.
    if not path.is_file() or path.name != 'snapshot.json':
        raise ValueError
    age = time.time() - path.stat().st_mtime
    if not 0 <= age <= hours * 3600:
        raise ValueError
    with path.open('rb') as src:
        marker = json.loads(src.read(8192))
    for value in (marker['sha256'], marker['files']['installation.json']):
        if not re.fullmatch('[0-9a-f]{64}', value):
            raise ValueError


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--console-port', type=int, default=8093)
    parser.add_argument('--gateway-port', type=int, default=8092)
    parser.add_argument('--reporting-port', type=int, default=8091)
    parser.add_argument('--snapshot', type=Path, help='Last completed private snapshot.json')
    parser.add_argument('--max-age-hours', type=int)
    args = parser.parse_args(argv)
    ports = {args.console_port, args.reporting_port, args.gateway_port}
    if len(ports) != 3 or not all(1 <= p <= 65535 for p in ports):
        parser.error('Choose three distinct TCP ports.')
    if ((args.snapshot is None) != (args.max_age_hours is None)
            or args.max_age_hours is not None and args.max_age_hours < 1):
        parser.error('Use --snapshot and a positive --max-age-hours together.')
    step = 'gateway version'
    try:
        version = (Path(__file__).resolve().parents[2] / 'VERSION').read_text().strip()
        probe(args.gateway_port, '/version', 200, ('version', version))
        step = 'catalog readiness'
        probe(args.gateway_port, '/ready', 200, ('status', 'ready'))
        for label, port, checks in (
                ('console', args.console_port, [('/', 200), ('/api/v1/connections', 404), ('/mcp', 404)]),
                ('reporting', args.reporting_port, [('/', 404), ('/session/login', 404), ('/api/v1/admin/me', 404),
                                                     ('/api/v1/connections', 401), ('/mcp', 405)])):
            for path, status in checks:
                step = f'{label} GET {path}'
                probe(port, path, status)
        if args.snapshot:
            step = 'backup completion or freshness'
            check_snapshot(args.snapshot, args.max_age_hours)
    except (OSError, HTTPException, ValueError, KeyError, TypeError, RecursionError):
        print(f'FAIL {step}', file=sys.stderr)
        return 1
    print('OK gateway, catalog and listener isolation' + (', backup marker' if args.snapshot else ''))
    return 0


if __name__ == '__main__':
    sys.exit(main())
