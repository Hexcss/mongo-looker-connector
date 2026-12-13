"""Cold metadata snapshots. The catalog archive and private host state stay separate."""

from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

import catalog
from installation import (CURRENT, LEGACY, SUPPORTED, Stack, docker, ports, private_dir, project_for,
                          require, sync_directory, write_json, write_private)

REQUIRED = {'root-password', 'control-password', 'control-uri', 'encryption-key', 'owner-email',
            'initialized', 'installation.json'}
OPTIONAL = {'trust/ca.pem', 'reporter-password', 'reporter-uri'}


def digest(file):
    sha = hashlib.sha256()
    for chunk in iter(lambda: file.read(1024 * 1024), b''):
        sha.update(chunk)
    return sha.hexdigest()


def copy_state(source, target, files):
    private_dir(source)
    (target / 'trust').mkdir(mode=0o700)
    hashes = {}
    for name in sorted(files):
        path = source / name
        require(path.is_file() and not path.is_symlink() and path.resolve().is_relative_to(source.resolve()),
                'Missing or invalid private installation file.')
        copied = target / name
        shutil.copyfile(path, copied)
        copied.chmod(0o400)
        with copied.open('rb') as f:
            hashes[name] = digest(f)
    return hashes


def transfer(stack, archive, *, extract):
    require(stack.has_volume(), 'Metadata volume is missing.')
    require(not docker('ps', '-q', '--filter', 'volume=' + stack.volume), 'Metadata volume must be offline.')
    mode = 'rw' if extract else 'ro'
    cmd = ['docker', 'run', '--rm', '--network=none', '--read-only', '-i',
           '--entrypoint', 'tar', '-v', f'{stack.volume}:/data/db:{mode},z', catalog.image_id(), '-C', '/data/db']
    if extract:
        subprocess.run([*cmd, '-xzf', '-'], stdin=archive, check=True)
    else:
        subprocess.run([*cmd, '--sparse', '-czf', '-', '.'], stdout=archive, check=True)


def backup_preflight(stack):
    running = stack.compose('ps', '--status', 'running', '--services', capture=True).splitlines()
    require({'mongo', *stack.services} <= set(running), 'Start all services before taking a backup.')
    require(stack.has_volume(), 'Metadata volume is missing.')
    # Only the previous pinned patch has a tested forward path.
    server = stack.compose('exec', '-T', 'mongo', 'mongod', '--version', capture=True).splitlines()[0]
    require(server == catalog.SERVER or (server, catalog.SERVER) == (catalog.LEGACY_SERVER, 'db version v7.0.50'),
            'Physical backup requires the same MongoDB version or the tested 7.0.25 to 7.0.50 transition.')
    if stack.config['release']['version'] != LEGACY:
        stack.maintenance('check-catalog')
    return server


@contextmanager
def phase(name):
    """Keep operator diagnostics safe even when the underlying error contains secrets."""
    try:
        yield
    except (Exception, SystemExit):
        print(f'Backup failed during {name}.', file=sys.stderr)
        raise


def stop_database(stack):
    stack.compose('stop', '-t', '90', 'mongo')
    # Docker can forcibly kill mongod when its shutdown deadline expires.
    # An offline volume alone does not establish a clean shutdown.
    cid = stack.compose('ps', '--all', '-q', 'mongo', capture=True)
    require(cid and docker('inspect', '-f', '{{.State.Status}} {{.State.ExitCode}}', cid) == 'exited 0',
            'MongoDB did not stop cleanly. Check the server before attempting another backup.')


def backup(stack, archive, private):
    """Stop writers before mongod. Never overwrite either half of an earlier backup."""
    require(not archive.exists() and not private.exists(), 'Choose two new backup destinations.')
    with phase('preflight'):
        server = backup_preflight(stack)
    with phase('state copy'):
        stack.record_legacy()
        private.mkdir(mode=0o700)
        files = REQUIRED | {name for name in OPTIONAL if (stack.state / name).exists()}
        hashes = copy_state(stack.state, private, files)
    with archive.open('x+b') as out:
        try:
            with phase('service shutdown'):
                stack.compose('stop', *reversed(stack.services))
            with phase('database shutdown'):
                stop_database(stack)
            with phase('archive creation'):
                transfer(stack, out, extract=False)
                os.fsync(out.fileno())
        finally:
            with phase('database restart'):
                stack.mongo()
            with phase('service restart'):
                stack.start()
        out.seek(0)
        write_json(private / 'snapshot.json', {'mongo': catalog.BASE if server == catalog.SERVER else catalog.LEGACY_IMAGE,
                                               'server': server, 'files': hashes, 'sha256': digest(out)})
    print('Snapshot complete. Store the private state separately from the database backup.')


def restore(state, args, release):
    """Restore only to a new project. No web service may run until access is reconciled."""
    archive, private = args.backup, args.state_backup
    private_dir(private)
    manifest = json.loads((private / 'snapshot.json').read_text())
    files = set(manifest['files'])
    supported = {(catalog.BASE, catalog.SERVER), (catalog.LEGACY_IMAGE, catalog.LEGACY_SERVER)}
    require((manifest['mongo'], manifest['server']) in supported and REQUIRED <= files <= REQUIRED | OPTIONAL,
            'Unsupported or incomplete backup.')
    with archive.open('rb') as src, tempfile.TemporaryDirectory(dir=state.parent) as tmp:
        require(digest(src) == manifest['sha256'], 'The catalog archive does not match the state backup.')
        src.seek(0)
        prepared = Path(tmp) / 'restore'
        prepared.mkdir(mode=0o700)
        require(copy_state(private, prepared, files) == manifest['files'], 'Backup state checksum mismatch.')
        config = json.loads((prepared / 'installation.json').read_text())
        require(config['release']['version'] in SUPPORTED and release['version'] == CURRENT,
                'Restore requires a compatible catalog and the current release image.')
        config.update(project=project_for(state), release=release, previous=None, **ports(args, config))
        stack = Stack(state, config)
        require(not stack.has_volume(), 'Restore requires an unused Compose volume.')
        write_json(prepared / 'installation.json', config)
        write_private(prepared / 'restoring', '')
        prepared.rename(state)
        sync_directory(state.parent)
        # Compose owns and labels this empty volume. Never extract files on the host.
        stack.compose('create', 'mongo')
        transfer(stack, src, extract=True)
    stack.mongo()
    stack.maintenance('check-catalog')
    stack.reset_owner(restored=True)
    (state / 'restoring').unlink()
    sync_directory(state)
    print('Restored in a new project. Reconcile accounts, grants and source access before routing traffic.')
    return stack
