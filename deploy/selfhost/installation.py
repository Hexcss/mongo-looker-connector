"""Private state and Docker Compose operations for the standalone installer."""

import base64
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import ssl
import subprocess
import tempfile
import time
import urllib.error
import urllib.request

from release_image import inspect_image

HERE = Path(__file__).resolve().parent
MONGO = 'mongo:7@sha256:a814f930db8c4514f5fe5dc3e489f58637fb7ee32a7b9bb0b7064d3274e90b8e'
SETTINGS = ('MLC_LOOKER_CONNECTOR_ID', 'MLC_LOOKER_GATEWAY_ORIGIN', 'MLC_MCP_ORIGIN', 'MLC_TRUSTED_PROXY_IP')
LEGACY, CURRENT = '0.12.0', '0.16.1'
PREVIOUS = (LEGACY, '0.13.0', '0.14.0', '0.15.0', '0.16.0')
SUPPORTED = (*PREVIOUS, CURRENT)
ORIGIN = re.compile(r'https://([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]*[a-z0-9])?(:[1-9][0-9]{0,4})?')


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def project_for(state):
    # Preserve the volume name used by installations from v0.7 onward.
    return 'mlc-' + hashlib.sha256(os.fsencode(state)).hexdigest()[:12]


def private_dir(path):
    require(path.is_dir() and not path.is_symlink() and path.stat().st_uid == os.getuid()
            and not path.stat().st_mode & 0o077, 'Use a private directory owned by the current user.')


def write_private(path, value):
    """Replace a state file atomically, including after an interrupted write."""
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
        f.write((value + '\n').encode())
        f.flush()
        os.fchmod(f.fileno(), 0o400)
        os.fsync(f.fileno())
    Path(f.name).replace(path)
    sync_directory(path.parent)


def sync_directory(path):
    fd = os.open(path, os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def write_json(path, value):
    write_private(path, json.dumps(value, sort_keys=True, indent=2))


def new_key():
    return base64.b64encode(secrets.token_bytes(32)).decode('ascii')


def initialize(state, owner, config, ca_file):
    with tempfile.TemporaryDirectory(dir=state.parent) as tmp:
        prepared = Path(tmp) / 'installation'
        prepared.mkdir(mode=0o700)
        control = secrets.token_urlsafe(32)
        values = {
            'root-password': secrets.token_urlsafe(32),
            'control-password': control,
            'control-uri': f'mongodb://gateway:{control}@mongo:27017/mlc_gateway',
            'encryption-key': new_key(),
            'owner-email': owner,
            'initial-owner-password': secrets.token_urlsafe(32),
        }
        if config['demo']:
            reporter = secrets.token_urlsafe(32)
            values['reporter-password'] = reporter
            values['reporter-uri'] = f'mongodb://reporter:{reporter}@mongo:27017/analytics'
        (prepared / 'trust').mkdir(mode=0o700)
        if ca_file:
            bundle = ca_file.read_text(encoding='ascii')
            require('PRIVATE KEY' not in bundle, 'Supply only public CA certificates.')
            ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT).load_verify_locations(cadata=bundle)
            values['trust/ca.pem'] = bundle.rstrip()
        for name, value in values.items():
            write_private(prepared / name, value)
        write_json(prepared / 'installation.json', config)
        prepared.rename(state)
        sync_directory(state.parent)


def settings(previous, updates):
    result = {k: updates.get(k, previous.get(k, '')) for k in SETTINGS}
    connector, origin, mcp, proxy = result.values()
    require((not connector and not origin) or
            (re.fullmatch(r'[A-Za-z0-9_-]{8,256}', connector) and ORIGIN.fullmatch(origin)),
            'Set both the Looker connector ID and its registered HTTPS origin, or clear both.')
    require(not mcp or ORIGIN.fullmatch(mcp), 'Use an HTTPS origin for MCP.')
    if proxy:
        ipaddress.ip_address(proxy)
    return result


def ports(args, current):
    gateway = args.gateway_port if args.gateway_port is not None else current.get('gateway', 8092)
    console = args.console_port if args.console_port is not None else current.get('console', 8091)
    require(gateway != console and all(1 <= p <= 65535 for p in (gateway, console)),
            'Choose two different TCP ports.')
    return {'gateway': gateway, 'console': console}


def wait_ready(url, expected=None):
    for _ in range(60):
        try:
            with urllib.request.urlopen(url, timeout=2) as response:
                if response.status == 200:
                    if expected:
                        require(json.load(response)['version'] == expected, 'Unexpected gateway version.')
                    return
        except (OSError, urllib.error.URLError):
            pass
        time.sleep(1)
    raise SystemExit('The service did not become ready. Inspect the Compose service status.')


def docker(*args):
    return subprocess.check_output(['docker', *args], text=True).strip()


class Stack:
    def __init__(self, state, config):
        self.state = state
        self.project = project_for(state)
        self.volume = self.project + '_metadata'
        self.config = config
        require(config['format'] == 1 and config['project'] == self.project
                and config['release']['version'] in SUPPORTED,
                'Wrong state path or unsupported installation format. Use restore for a new path.')
        self.env = os.environ.copy()  # Keep the caller's Docker context.
        self.env.update(settings({}, config['settings']), MLC_STATE_DIR=str(state),
                        MLC_INSTALL_UID=str(os.getuid()), MLC_INSTALL_GID=str(os.getgid()),
                        MLC_GATEWAY_PORT=str(config['gateway']), MLC_CONSOLE_PORT=str(config['console']),
                        MLC_SELFHOST_IMAGE=config['release']['image'])

    def compose(self, *args, capture=False):
        result = subprocess.run(['docker', 'compose', '-p', self.project, '-f', str(HERE / 'compose.yaml'), *args],
                                env=self.env, stdout=subprocess.PIPE if capture else None, check=True, text=True)
        return result.stdout.strip() if capture else None

    def verify_image(self):
        image = self.config['release']['image']
        require(re.fullmatch('sha256:[0-9a-f]{64}', image) and inspect_image(image) == image,
                'The pinned gateway image is unavailable. Reload the matching release archive.')

    def record_legacy(self):
        """Persist the original installation only after preflight, before stopping either service."""
        manifest = self.state / 'installation.json'
        if not manifest.exists():
            require(self.config['release']['version'] == LEGACY, 'Missing installation manifest.')
            (self.state / 'trust').mkdir(exist_ok=True, mode=0o700)
            write_json(manifest, self.config)

    def has_volume(self):
        names = docker('volume', 'ls', '-q', '--filter', 'name=^' + self.volume + '$')
        if self.volume not in names.splitlines():
            return False
        labels = json.loads(docker('volume', 'inspect', '--format', '{{json .Labels}}', self.volume)) or {}
        require(labels.get('com.docker.compose.project') == self.project and
                labels.get('com.docker.compose.volume') == 'metadata', 'Unexpected metadata volume ownership.')
        return True

    def mongo(self):
        # Do not silently provision an empty database when state was moved or a volume was lost.
        if (self.state / 'initialized').exists():
            require(self.has_volume(), 'Metadata volume is missing. Restore the matching backup.')
        self.compose('up', '--wait', '--no-recreate', '-d', 'mongo')

    def bootstrap(self):
        reporter = []
        if self.config['demo']:
            reporter = ['-v', f'{self.state}/reporter-password:/run/secrets/reporter_password:ro,z']
        self.compose('run', '--rm', '-T', '--no-deps', *reporter, 'provision')
        self.maintenance('init-owner', 'initial-owner-password')
        write_private(self.state / 'initialized', '')

    def maintenance(self, command, password=None):
        opts = []

        def mount(name, key):
            path = self.state / name
            require(path.is_file() and not path.is_symlink(), 'Missing maintenance credential file.')
            opts.extend(['-v', f'{path}:/run/secrets/{name}:ro,z', '-e', f'{key}=/run/secrets/{name}'])

        if password:
            mount(password, 'MLC_OWNER_PASSWORD_FILE')
        if command == 'init-owner' and self.config['demo']:
            mount('reporter-uri', 'MLC_SAMPLE_REPORTER_URI_FILE')
        if command == 'rotate-key':
            mount('encryption-key.next', 'MLC_NEXT_KEY_FILE')
        self.compose('run', '--rm', '-T', '--no-deps', *opts, 'maintenance', command)

    def start(self):
        self.verify_image()
        self.compose('up', '-d', '--no-build', '--pull', 'never', '--no-deps', 'gateway', 'console')
        for service in ('gateway', 'console'):
            cid = self.compose('ps', '-q', service, capture=True)
            require(cid and docker('inspect', '-f', '{{.Image}}', cid) == self.config['release']['image'],
                    'Unexpected running image.')
        wait_ready(f"http://127.0.0.1:{self.config['gateway']}/version", self.config['release']['version'])
        wait_ready(f"http://127.0.0.1:{self.config['console']}/")

    def reset_owner(self, restored=False):
        write_private(self.state / 'recovery-password', secrets.token_urlsafe(32))
        self.maintenance('sanitize-restore' if restored else 'recover-owner', 'recovery-password')
        # A recovered account can never use the bootstrap password again.
        (self.state / 'initial-owner-password').unlink(missing_ok=True)
