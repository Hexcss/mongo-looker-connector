#!/usr/bin/env python3
"""Exercise the real installer on disposable loopback stacks and an independent TLS source."""
import argparse
from contextlib import ExitStack
from datetime import datetime, timedelta, timezone
import errno
import hashlib
from http import client, cookies
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import socket
import subprocess
import sys
import tempfile
import time
from urllib.parse import parse_qs, quote, urlsplit


ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'deploy/sandbox'))
from reviewed_grants import reviewed_grants

SELFHOST = ROOT / 'deploy/selfhost'
CURRENT = (ROOT / 'VERSION').read_text().strip()
PREVIOUS = '0.16.1'
SPLIT_PREVIOUS = '0.17.0'
RC_PREVIOUS = '1.0.0-rc.3'
MONGO = (ROOT / 'tests/local/Dockerfile').read_text().split()[1]
OWNER = 'owner@example.invalid'
HANDOFF = {'MLC_LOOKER_CONNECTOR_ID': 'fixture-connector', 'MLC_LOOKER_GATEWAY_ORIGIN': 'https://reports.example.invalid'}
GRANTS = [{'datasetId': 'revenue', 'fields': ['order', 'total']}]
PIPELINE = [{'$sort': {'amount': -1, '_id': 1}}, {'$project': {'_id': 0, 'order': '$_id', 'total': '$amount', 'note': 1}}]
ROWS = [['z', 42], ['b', 5], ['c', 5]]


def docker(*args):
    return subprocess.run(['docker', *args], capture_output=True, check=True, text=True, timeout=180).stdout.strip()


def fixture(directory, cleanup, *, image=MONGO, seed=None):
    # No exposed port. MongoDB credentials and the TLS private key stay in the private temp directory.
    directory.mkdir()
    cert = directory / 'cert.pem'
    key = directory / 'key.pem'
    subprocess.run(['openssl', 'req', '-new', '-x509', '-nodes', '-days', '1', '-newkey', 'rsa:2048',
                    '-subj', '/CN=orders-db', '-addext', 'subjectAltName=DNS:orders-db,DNS:localhost,IP:127.0.0.1',
                    '-keyout', key, '-out', cert], check=True, capture_output=True)
    (directory / 'server.pem').write_bytes(key.read_bytes() + cert.read_bytes())
    password = secrets.token_urlsafe(24)
    (directory / 'password').write_text(password)
    if seed is None:
        seed = """
        sales.orders.insertMany([{_id:'c', amount:5, note:'C'}, {_id:'z', amount:42, note:'Z', orderedAt:ISODate('2026-11-01T12:00:00Z')}, {_id:'b', amount:5, note:'B'}]);
        sales.shipping_zones.insertOne({_id:'z', region:'EU-South'});
        """
    (directory / 'seed.js').write_text("""
        const admin = db.getSiblingDB('admin');
        const root = require('crypto').randomBytes(24).toString('hex');
        admin.createUser({user: 'setup', pwd: root, roles: ['root']});
        if (!admin.auth('setup', root).ok) quit(1);
        const sales = db.getSiblingDB('sales');
    """ + seed + """
        sales.createUser({user: 'reader', pwd: require('fs').readFileSync('/seed/password','utf8'), roles: ['read']});
    """)
    source = start_seeded_source(directory, cleanup, image=image)
    return source, cert, f'mongodb://reader:{password}@orders-db:27017/sales?tls=true&directConnection=true'


def start_seeded_source(directory, cleanup, *, image=MONGO):
    """Create a fresh in-memory source from a fixture's independent TLS and seed files."""
    uid, gid = os.getuid(), os.getgid()
    source = docker('run', '--rm', '--detach', '--user', f'{uid}:{gid}', '--tmpfs', f'/data/db:uid={uid},gid={gid}',
                    '-v', f'{directory}:/seed:ro,Z', '--entrypoint', 'mongod', image, '--bind_ip_all', '--auth',
                    '--tlsMode', 'requireTLS', '--tlsCertificateKeyFile', '/seed/server.pem',
                    '--tlsCAFile', '/seed/cert.pem', '--tlsAllowConnectionsWithoutCertificates')
    cleanup.callback(docker, 'stop', source)
    shell = ['exec', '-e', 'HOME=/tmp', source, 'mongosh', '--quiet', '--tls', '--tlsCAFile', '/seed/cert.pem']
    for attempt in range(30):
        try:
            docker(*shell, '--eval', 'db.adminCommand({ping: 1})')
            break
        except subprocess.CalledProcessError:
            if attempt == 29:
                raise
            time.sleep(1)
    docker(*shell, '--file', '/seed/seed.js')
    return source


def request(port, method, path, body=None, expected=200, cache=None, **headers):
    conn = client.HTTPConnection('127.0.0.1', port, timeout=20)
    try:
        conn.request(method, path, json.dumps(body) if body is not None else None, headers={
            'Content-Type': 'application/json', 'Origin': f'http://127.0.0.1:{port}', **headers,
        })
        response = conn.getresponse()
        data = response.read()
        if response.status != expected:
            raise RuntimeError(f'{method} {path}: HTTP {response.status}, expected {expected}')
        disposition = response.getheader('X-MLC-Cache')
        if cache is not None:
            assert disposition == cache
        if expected >= 400:
            assert disposition != 'HIT'
        if path == '/session/login' and expected == 204:
            cookie = cookies.SimpleCookie(response.getheader('Set-Cookie'))['__Host-mlc-session']
            return cookie.key + '=' + cookie.value
        if data and expected < 400:
            return json.loads(data)
    finally:
        conn.close()


def reserve_listener(reservations):
    # Keep Docker listeners out of the runner's ephemeral client port range.
    probe = reservations.enter_context(socket.socket())
    for _ in range(100):
        try:
            probe.bind(('127.0.0.1', 20000 + secrets.randbelow(10000)))
        except OSError as exc:
            if exc.errno != errno.EADDRINUSE:
                raise
        else:
            return probe.getsockname()[1]
    raise RuntimeError('No free loopback port for the standalone fixture.')


class Installation:
    def __init__(self, state, cleanup):
        self.state = state
        self.project = 'mlc-' + hashlib.sha256(os.fsencode(state)).hexdigest()[:12]
        # Source and recovery stacks are both allocated before either one starts.
        self.reservations = cleanup.enter_context(ExitStack())
        self.gateway, self.console, self.reporting = (reserve_listener(self.reservations) for _ in range(3))
        self.ports = ['--gateway-port', str(self.gateway), '--console-port', str(self.console),
                      '--reporting-port', str(self.reporting)]
        self.installer = SELFHOST
        self.combined = False
        cleanup.callback(self.down)

    def down(self):
        env = dict(os.environ, MLC_SELFHOST_IMAGE='unused', MLC_CATALOG_IMAGE='unused', MLC_STATE_DIR=str(self.state),
                   MLC_INSTALL_UID=str(os.getuid()), MLC_INSTALL_GID=str(os.getgid()))
        subprocess.run(['docker', 'compose', '-p', self.project, '-f', SELFHOST / 'compose.yaml',
                        'down', '--volumes'], check=True, env=env, capture_output=True)

    def run(self, action, *options, fail=False, **settings):
        env = {k: v for k, v in os.environ.items() if not k.startswith(('MLC_', 'COMPOSE_'))}
        cmd = [sys.executable, '-B', self.installer / 'init.py', action, '--state-dir', self.state, *options]
        self.reservations.close()
        result = subprocess.run(cmd, env={**env, **settings}, capture_output=True, timeout=180, text=True)
        # Never include secret files or raw command output in CI logs, even for an expected failure.
        for name in ('initial-owner-password', 'recovery-password', 'control-password', 'root-password', 'encryption-key'):
            path = self.state / name
            if path.is_file():
                assert path.read_text().strip() not in result.stdout + result.stderr
        if bool(result.returncode) != fail:
            stages = re.findall(self.project + r'-(mongo|console|reporting|gateway|maintenance|provision)-', result.stderr)
            stage = stages[-1] if stages else 'no Compose service reported'
            phases = re.findall(r'^Backup failed during (preflight|state copy|service shutdown|database shutdown|'
                                r'archive creation|database restart|service restart)\.$', result.stderr, re.MULTILINE)
            if phases:
                stage += ', failed during ' + ', '.join(phases)
            for pattern, reason in ((r'address already in use|port is already allocated', 'port conflict'),
                                    (r'no space left on device', 'out of disk space'),
                                    (r'address pools have been fully subnetted', 'network pool exhausted'),
                                    (r'The service did not become ready', 'readiness timeout')):
                if re.search(pattern, result.stderr, re.IGNORECASE):
                    stage += ', ' + reason
                    break
            raise RuntimeError(f'{self.state.name}: installer {action} exited {result.returncode} '
                               f'(expected failure: {fail}, last service: {stage})')

    def attach(self, source):
        docker('network', 'connect', '--alias', 'orders-db', self.project + '_default', source)

    def service(self, name):
        cid, = docker('ps', '-q', '--filter', 'label=com.docker.compose.project=' + self.project,
                      '--filter', 'label=com.docker.compose.service=' + name).splitlines()
        return cid

    def catalog_image(self):
        return docker('inspect', '--format', '{{.Image}}', self.service('mongo'))

    def login(self, password, expected=204):
        self.session = request(self.console, 'POST', '/session/login', {'email': OWNER, 'password': password}, expected)

    def admin(self, path, body=None, expected=200, method=None):
        return request(self.console, method or ('POST' if body is not None else 'GET'), '/api/v1/admin/' + path,
                       body, expected, Cookie=self.session, **{'X-MLC-Request': 'console'})

    def change_password(self, filename):
        path = self.state / filename
        assert path.stat().st_mode & 0o077 == 0
        temporary = path.read_text().strip()
        self.login(temporary)
        assert self.admin('me')['mustChangePassword']
        self.admin('connections', expected=403)
        self.password = secrets.token_urlsafe(24)
        self.admin('password', {'currentPassword': temporary, 'newPassword': self.password}, 204)
        self.admin('me', expected=401)
        path.unlink()
        self.login(self.password)
        assert not self.admin('me')['mustChangePassword']

    def issue(self, label):
        grants = reviewed_grants(GRANTS, self.admin)
        return self.admin('tokens', {'label': label, 'grants': grants}, 201)

    def query(self, token, expected=200, fields=None):
        body = {'connectionId': '@datasets', 'database': 'published', 'collection': 'revenue',
                'fields': fields or GRANTS[0]['fields'], 'chartOrder': True}
        return request(self.console if self.combined else self.reporting, 'POST', '/api/v1/query', body, expected, **{'X-MLC-Token': token['secret']})

    def publish(self, name):
        return self.admin('workspace/open', {'id': name, 'connectionId': 'shop', 'database': 'sales',
                                             'collection': 'orders', 'pipeline': PIPELINE}, 201)

    def install(self, archive, source, cert, uri, version=CURRENT):
        self.combined = version == PREVIOUS
        ports = self.ports
        if self.combined and self.installer != SELFHOST:
            # Exercise the actual old installer on what will become the public listener.
            self.private = self.console
            self.console = self.reporting
            ports = ['--gateway-port', str(self.gateway), '--console-port', str(self.console)]
        self.run('up', *ports, '--owner', OWNER, '--archive', archive, '--ca-file', cert, **HANDOFF)
        self.attach(source)
        self.change_password('initial-owner-password')
        assert self.admin('connections')['connections'] == []
        assert not (self.state / 'reporter-password').exists()
        docker('exec', self.service('mongo'), 'mongosh', '--quiet', '--eval', """
            const password = require('fs').readFileSync('/run/secrets/root_password', 'utf8').trim();
            if (!db.getSiblingDB('admin').auth('bootstrap', password).ok) quit(1);
            const sample = db.getSiblingDB('analytics');
            if (sample.getUser('reporter') || sample.getCollectionNames().length) quit(2);
        """)
        self.editor = self.admin('users', {'email': 'editor@example.invalid', 'role': 'editor'}, 201)
        self.connection = self.admin('connections', {'id': 'shop', 'databases': {'sales': ['orders']}, 'uri': uri}, 201)
        assert self.connection['managed'] and 'uri' not in self.connection
        self.connection, = self.admin('connections')['connections']
        self.link = self.publish('revenue')
        params = parse_qs(urlsplit(self.link['url']).query)
        assert params['connectorId'] == [HANDOFF['MLC_LOOKER_CONNECTOR_ID']]
        assert json.loads(params['connectorConfig'][0])['gatewayOrigin'] == quote(HANDOFF['MLC_LOOKER_GATEWAY_ORIGIN'], safe='')
        self.dataset, = self.admin('datasets')['datasets']
        assert json.dumps(self.dataset['pipeline']) == json.dumps(PIPELINE)
        self.active, self.revoked = self.issue('report'), self.issue('retired')
        assert self.query(self.revoked)['rows'] == ROWS
        self.admin('tokens/' + self.revoked['token']['id'], {}, 204, 'DELETE')

    def verify(self, version):
        self.combined = version == PREVIOUS
        assert request(self.gateway, 'GET', '/version')['version'] == version
        self.login(self.password)
        assert sorted(u['role'] for u in self.admin('users')['users'] if not u['disabled']) == ['editor', 'owner']
        for resource, saved in [('connections', self.connection), ('datasets', self.dataset)]:
            actual, = self.admin(resource)[resource]
            stamp = actual.pop('grantRevision', None)
            assert stamp
            if 'grantRevision' in saved:
                assert stamp == saved['grantRevision']
            assert actual == {k: v for k, v in saved.items() if k != 'grantRevision'}
        assert self.admin('workspace/looker/revenue') == self.link
        grants = {k['id']: k['grants'] for k in self.admin('tokens')['tokens'] if not k['revoked']}
        assert grants == {self.active['token']['id']: GRANTS}
        assert self.query(self.active)['rows'] == ROWS
        self.query(self.active, 400, ['note'])
        self.query(self.revoked, 401)
        if not self.combined:
            request(self.console, 'GET', '/', expected=404, Host='reports.example.invalid')
            request(self.console, 'GET', '/api/v1/connections', expected=404,
                    **{'X-MLC-Token': self.active['secret']})
            request(self.console, 'POST', '/mcp', {}, 404)
            request(self.reporting, 'GET', '/api/v1/connections', expected=401)
            for path in ('/', '/admin/console.js', '/api/v1/admin/me', '/api/v1/admin/tokens'):
                request(self.reporting, 'GET', path, expected=404, Cookie=self.session,
                        **{'X-MLC-Token': self.active['secret'], 'X-MLC-Request': 'console'})
            request(self.reporting, 'POST', '/session/login', {}, 404)
            assert docker('exec', self.service('mongo'), 'mongod', '--version').splitlines()[0] == 'db version v7.0.50'



def continuity(live, uri):
    import continuity_smoke

    def admin(method, path, body=None, expected=200):
        return live.admin(path, body, expected, method)

    def query(secret, body, expected=200, cache=None):
        return request(live.reporting, 'POST', '/api/v1/query', body, expected, cache, **{'X-MLC-Token': secret})

    continuity_smoke.verify(admin, query, uri, 'sales')


def recover_and_restore(live, restored, archive, source):
    previous = live.password
    live.run('recover-owner')
    live.admin('me', expected=401)
    live.login(previous, 401)
    live.change_password('recovery-password')
    live.verify(CURRENT)

    key = live.state / 'encryption-key'
    retired = live.state.parent / 'retired-key'
    shutil.copy(key, retired)
    live.run('rotate-key')
    assert key.read_bytes() != retired.read_bytes()
    # A running gateway may still have the in-memory key. Preflight must reject
    # the retired file before changing the catalog or trusting a healthy /version.
    current = live.state.parent / 'current-key'
    shutil.copy(key, current)
    retired.replace(key)
    try:
        live.run('up', fail=True)
    finally:
        current.replace(key)
    live.run('up')
    live.verify(CURRENT)
    live.admin('mcp', {'enabled': True}, method='PUT')
    expiry = datetime.now(timezone.utc) + timedelta(hours=1)
    agent = live.admin('mcp/tokens', {'label': 'agent', 'grants': reviewed_grants(GRANTS, live.admin), 'expiresAt': expiry.isoformat()}, 201)
    print('PASS owner recovery, forced password change, session invalidation, key rotation and retired-key refusal', flush=True)

    directory = live.state.parent
    state_backup = directory / 'snapshot-state'
    catalog = directory / 'catalog.tar.gz'
    snapshot = ['--backup', catalog, '--state-backup', state_backup]
    live.run('backup', *snapshot)
    subprocess.run([sys.executable, '-B', SELFHOST / 'health.py', *live.ports,
                    '--snapshot', state_backup / 'snapshot.json', '--max-age-hours', '1'], check=True)
    assert catalog.stat().st_size > 0 and not catalog.stat().st_mode & 0o077
    assert not state_backup.stat().st_mode & 0o077
    live.publish('after-backup')
    before_restore = {d['id'] for d in live.admin('datasets')['datasets']}
    assert before_restore == {'revenue', 'after-backup'}
    live.admin('tokens/' + live.active['token']['id'], {}, 204, 'DELETE')
    live.query(live.active, 401)
    # Leave only the backup pair and the independent reporting database available.
    docker('network', 'disconnect', live.project + '_default', source)
    live.down()
    live.state.rename(directory / 'unavailable')
    assert not docker('volume', 'ls', '-q', '--filter', 'name=^' + live.project + '_metadata$')
    archive_age = time.time() - catalog.stat().st_mtime
    started = time.monotonic()
    restored.run('restore', *snapshot, *restored.ports, '--archive', archive)
    restored.attach(source)
    restored.session = live.session
    restored.admin('me', expected=401)
    restored.login(live.password, 401)
    restored.query(live.revoked, 401)
    restored.query(live.active, 401)
    restored.change_password('recovery-password')
    assert sorted((u['role'], u['disabled']) for u in restored.admin('users')['users']) == [('editor', True), ('owner', False)]
    assert not restored.admin('mcp')['enabled']
    key, = restored.admin('mcp/tokens')['tokens']
    assert key['id'] == agent['token']['id'] and key['revoked']
    assert restored.admin('connections')['connections'] == [live.connection]
    recovered = restored.admin('datasets')['datasets']
    assert recovered == [live.dataset]
    missing = before_restore - {d['id'] for d in recovered}
    assert missing == {'after-backup'}
    assert restored.admin('workspace/looker/revenue') == live.link
    assert restored.query(restored.issue('reviewed'))['rows'] == ROWS
    print(f'PASS restore to a fresh volume from a {archive_age:.1f}s-old archive. '
          f'{len(missing)} later dataset omitted, old access denied, original report verified in '
          f'{time.monotonic()-started:.1f}s.', flush=True)

    # Team members exposes Reset password only after the owner enables the account.
    editor = live.editor['user']
    path = 'users/' + editor['id']
    stale = next(u for u in restored.admin('users')['users'] if u['id'] == editor['id'])
    enabled = restored.admin(path, {'role': 'editor', 'disabled': False, 'revision': stale['revision']}, method='PUT')
    request(restored.console, 'POST', '/session/login',
            {'email': editor['email'], 'password': live.editor['temporaryPassword']}, 401)
    reset = restored.admin(path + '/reset-password', {'revision': enabled['user']['revision']})
    restored.session = request(restored.console, 'POST', '/session/login',
                               {'email': editor['email'], 'password': reset['temporaryPassword']}, 204)
    assert restored.admin('me')['mustChangePassword']
    restored.admin('connections', expected=403)
    print('PASS re-enabled editor must replace a fresh password and cannot reuse the previous one', flush=True)


def assert_closed(port):
    with socket.socket() as probe:
        probe.settimeout(2)
        assert probe.connect_ex(('127.0.0.1', port)) != 0, 'Legacy public listener is still serving'


def upgrade_and_rollback(legacy, previous, archive, source, copy, patched_image):
    backup = legacy.state.parent / 'before-upgrade.tar.gz'
    private = legacy.state.parent / 'before-upgrade-state'
    legacy.run('backup', '--backup', backup, '--state-backup', private)
    assert backup.stat().st_size > 0 and (private / 'snapshot.json').is_file()
    legacy.verify(previous)
    old_installer = legacy.installer != SELFHOST
    migration = legacy.combined and old_installer
    recipe = Path('security/catalog.Dockerfile')
    replace_catalog = migration or (legacy.installer.parent / recipe).read_bytes() != (SELFHOST.parent / recipe).read_bytes()
    legacy.installer = SELFHOST
    if old_installer:
        assert (legacy.catalog_image() != patched_image) == replace_catalog
        server = 'db version v7.0.25' if migration else 'db version v7.0.50'
        assert json.loads((private / 'snapshot.json').read_text())['server'] == server
        copy.run('restore', '--backup', backup, '--state-backup', private, *copy.ports, '--archive', archive)
        assert copy.catalog_image() == patched_image
        copy.attach(source)
        copy.change_password('recovery-password')
        copy.query(legacy.active, 401)
        assert copy.query(copy.issue('replacement'))['rows'] == ROWS
        docker('network', 'disconnect', copy.project + '_default', source)
        copy.down()
        if migration:
            legacy.console = legacy.private
        print(f'PASS v{previous} paired backup restored onto the patched catalog', flush=True)
    # Interrupt the upgrade after Compose updates the gateway but before updating
    # the console. Real Docker handles the retry and rollback without this shim.
    shim = legacy.state.parent / 'docker'
    shim.write_text("""#!/usr/bin/env python3
import os
import subprocess
import sys
if sys.argv[1] == 'compose' and 'up' in sys.argv and 'gateway' in sys.argv and 'console' in sys.argv:
    sys.argv.remove('console')
    subprocess.run([os.environ['REAL_DOCKER'], *sys.argv[1:]], check=True)
    sys.exit(42)
os.execv(os.environ['REAL_DOCKER'], sys.argv)
""")
    shim.chmod(0o700)
    legacy.run('upgrade', '--console-port', str(legacy.console), '--archive', archive, fail=True,
               PATH=str(shim.parent) + os.pathsep + os.environ['PATH'], REAL_DOCKER=shutil.which('docker'))
    pending = json.loads((legacy.state / 'pending.json').read_text())
    old, new = (pending[side]['release']['image'] for side in ('from', 'to'))
    assert old != new
    legacy.run('up', fail=True)
    assert docker('inspect', '--format', '{{.Image}}', legacy.service('gateway')) == new
    assert legacy.catalog_image() == patched_image
    if replace_catalog:
        # Replacing the catalog stops both proxies. The shim starts the gateway alone.
        assert not docker('ps', '-q', '--filter', 'label=com.docker.compose.project=' + legacy.project,
                          '--filter', 'label=com.docker.compose.service=console')
        assert_closed(legacy.console)
    else:
        assert docker('inspect', '--format', '{{.Image}}', legacy.service('console')) == old
    if replace_catalog or legacy.combined:
        assert_closed(legacy.reporting)
    else:
        assert docker('inspect', '--format', '{{.Image}}', legacy.service('reporting')) == old
        request(legacy.reporting, 'GET', '/api/v1/admin/me', expected=404, Cookie=legacy.session)
    legacy.run('upgrade', '--archive', archive)
    assert not (legacy.state / 'pending.json').exists()
    assert legacy.catalog_image() == patched_image
    legacy.verify(CURRENT)
    legacy.run('rollback')
    assert legacy.catalog_image() == patched_image
    legacy.verify(previous)
    if legacy.combined:
        assert_closed(legacy.reporting)
    legacy.run('upgrade', '--archive', archive)
    assert legacy.catalog_image() == patched_image
    legacy.verify(CURRENT)
    print(f'PASS v{previous} backup, interrupted v{CURRENT} upgrade, retry and rollback with original users, '
          'roles, grants, pipeline and report', flush=True)


def main():
    if not __debug__:
        raise SystemExit('Run with Python assertions enabled.')
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('candidate', type=Path, help=f'v{CURRENT} Docker save archive with adjacent SHA256SUMS')
    parser.add_argument('previous', type=Path, help=f'v{PREVIOUS} archive with adjacent SHA256SUMS')
    parser.add_argument('--previous-installer', type=Path, help='Trusted v0.16.1 deploy/selfhost directory')
    parser.add_argument('--split-previous', type=Path, help=f'v{SPLIT_PREVIOUS} archive with adjacent SHA256SUMS')
    parser.add_argument('--split-installer', type=Path, help=f'Trusted v{SPLIT_PREVIOUS} deploy/selfhost directory')
    parser.add_argument('--rc-previous', type=Path, help=f'v{RC_PREVIOUS} archive with adjacent SHA256SUMS')
    parser.add_argument('--rc-installer', type=Path, help=f'Trusted v{RC_PREVIOUS} deploy/selfhost directory')
    args = parser.parse_args()
    if bool(args.split_previous) != bool(args.split_installer):
        parser.error('Supply --split-previous and --split-installer together.')
    if bool(args.rc_previous) != bool(args.rc_installer):
        parser.error('Supply --rc-previous and --rc-installer together.')
    os.umask(0o077)
    with tempfile.TemporaryDirectory(prefix='mlc-selfhost-') as tmp, ExitStack() as cleanup:
        root = Path(tmp)
        live = Installation(root / 'live', cleanup)
        restored = Installation(root / 'restored', cleanup)
        source, cert, uri = fixture(root / 'fixture', cleanup)
        live.install(args.candidate, source, cert, uri)
        live.verify(CURRENT)
        patched_image = live.catalog_image()
        continuity(live, uri)
        docker('stop', live.service('console'), live.service('gateway'))
        live.run('up')
        live.verify(CURRENT)
        print('PASS release install, TLS read-only source, publication, field limits and restart with handoff', flush=True)
        recover_and_restore(live, restored, args.candidate, source)
        assert restored.catalog_image() == patched_image
        releases = [(PREVIOUS, args.previous, args.previous_installer)]
        if args.split_previous:
            releases.append((SPLIT_PREVIOUS, args.split_previous, args.split_installer))
        if args.rc_previous:
            releases.append((RC_PREVIOUS, args.rc_previous, args.rc_installer))
        for previous, archive, installer in releases:
            directory = root / previous
            directory.mkdir()
            with ExitStack() as migration:
                legacy = Installation(directory / 'legacy', migration)
                copy = Installation(directory / 'copy', migration)
                # Stop the source first, even on failure. An attached source prevents
                # Compose from removing the network when it tears down the stack.
                db, ca, address = fixture(directory / 'fixture', migration)
                if installer:
                    legacy.installer = installer.resolve()
                legacy.install(archive, db, ca, address, version=previous)
                legacy.verify(previous)
                upgrade_and_rollback(legacy, previous, args.candidate, db, copy, patched_image)
            for stack in (legacy, copy):
                assert not docker('network', 'ls', '-q', '--filter', 'label=com.docker.compose.project=' + stack.project), \
                    f'v{previous} left a migration network behind'


if __name__ == '__main__':
    main()
