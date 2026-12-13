#!/usr/bin/env python3
"""Install and maintain a private MongoDB-backed gateway and console."""

import argparse
from email.errors import HeaderParseError
from email.headerregistry import Address
import fcntl
import json
import os
from pathlib import Path
import subprocess
import tempfile

from installation import (CURRENT, HERE, LEGACY, PREVIOUS, SETTINGS, SUPPORTED, Stack, docker, initialize, new_key,
                          ports, private_dir, project_for, require, settings, sync_directory,
                          wait_ready, write_json, write_private)
from release_image import ReleaseError, inspect_image, load_release
import snapshot


def owner_email(raw):
    try:
        addr = Address(addr_spec=raw or '')
        if addr.username and addr.domain and addr.addr_spec == raw and len(raw) <= 254:
            return raw
    except (HeaderParseError, ValueError):
        pass
    raise SystemExit('Supply --owner with the primary email address on first initialization.')


def release(args):
    if args.demo:
        with tempfile.TemporaryDirectory() as tmp:
            iid = Path(tmp) / 'image'
            subprocess.run(['docker', 'build', '--iidfile', iid, str(HERE.parents[1])], check=True)
            return {'image': inspect_image(iid.read_text().strip()), 'version': CURRENT}
    require(args.archive, 'Supply a verified --archive or choose --demo to build the sample workspace.')
    image, version = load_release(args.archive, args.checksums or args.archive.with_name('SHA256SUMS'))
    require(version in SUPPORTED, 'Unsupported release for this installer.')
    return {'image': image, 'version': version}


def legacy_config(state):
    """Adopt a running v0.12.0 installer without guessing its ports, image or handoff."""
    project = project_for(state)
    config = {'format': 1, 'project': project, 'demo': True, 'previous': None}
    env = {}
    for service in ('gateway', 'console'):
        cid = docker('ps', '-q', '--filter', 'label=com.docker.compose.project=' + project,
                     '--filter', 'label=com.docker.compose.service=' + service)
        require(len(cid.splitlines()) == 1, 'Start both original v0.12.0 services before adoption.')
        row = json.loads(docker('inspect', cid))[0]
        address, = row['NetworkSettings']['Ports']['8080/tcp']
        require(address['HostIp'] == '127.0.0.1', 'Expected a loopback installation.')
        config[service] = int(address['HostPort'])
        for item in row['Config']['Env']:
            key, _, value = item.partition('=')
            if key in SETTINGS:
                env[key] = value
        require(config.setdefault('release', {'image': row['Image'], 'version': LEGACY})['image'] == row['Image'],
                'Both services must use the same release image.')
    config['settings'] = settings({}, env)
    wait_ready(f"http://127.0.0.1:{config['gateway']}/version", LEGACY)
    return config


def transition(state, current, args):
    """Journal both sides until every running service matches the selected image."""
    pending = state / 'pending.json'
    if pending.exists():
        change = json.loads(pending.read_text())
        older, newer = change['from'], change['to']
        target = newer if args.action == 'upgrade' else older
        require(args.console_port is None or args.console_port == ports(None, target)['console'],
                'Retry with the same private console port or roll back.')
        if args.archive:
            require(target['release'] == release(args), 'Retry with the same upgrade image or roll back.')
    elif args.action == 'upgrade':
        older = dict(current, **ports(args, current))
        candidate = release(args)
        require(candidate['version'] == CURRENT and current['release']['version'] in PREVIOUS,
                f'This installer upgrades supported releases from v{LEGACY} through v{PREVIOUS[-1]} to v{CURRENT}.')
        newer = target = dict(older, release=candidate, previous=current['release'])
    else:
        require(current.get('previous'), 'There is no previous release to roll back to.')
        newer = current
        older = target = dict(current, release=current['previous'], previous=None)

    stack = Stack(state, target)
    stack.verify_image()
    # Check with the newer binary even on rollback. Legacy images lack this command.
    check = Stack(state, newer)
    if target is not newer:
        check.verify_image()
    check.mongo()
    check.maintenance('check-catalog')
    stack.compose('config', '--quiet')
    Stack(state, current).record_legacy()
    if not pending.exists():
        write_json(pending, {'from': older, 'to': newer})
    if 'reporting' not in current:
        # A partial upgrade must not leave the old combined listener behind.
        stack.compose('stop', 'console')
    if args.action == 'upgrade':
        stack.mongo(upgrade=True)
    stack.start()
    write_json(state / 'installation.json', stack.config)
    pending.unlink()
    sync_directory(state)
    return stack


def existing(state, args):
    private_dir(state)
    require(not (state / 'restoring').exists(), 'Incomplete restore. Keep this stack offline and restore to a fresh path.')
    require(not (state / 'pending.json').exists() or args.action in ('upgrade', 'rollback'),
            'Interrupted upgrade. Retry upgrade or run rollback.')
    require(not (state / 'encryption-key.next').exists() or args.action == 'rotate-key',
            'Key rotation is pending. Run rotate-key again before starting services.')
    if args.owner:
        require((state / 'owner-email').read_text().strip().lower() == args.owner.lower(),
                'The installation belongs to a different owner.')
    manifest = state / 'installation.json'
    if manifest.exists():
        config = json.loads(manifest.read_text())
    else:
        require((state / 'initialized').exists() and args.action in ('upgrade', 'backup'),
                'A legacy installation needs backup or upgrade with its original services running.')
        config = legacy_config(state)

    initialized = (state / 'initialized').is_file()
    require(initialized or args.action == 'up', 'Finish initializing this installation first.')
    require(not args.demo or config['demo'], 'Cannot add demo records to an existing installation.')
    if args.action in ('upgrade', 'rollback'):
        return transition(state, config, args)
    if args.action == 'up':
        if args.archive:
            require(release(args) == config['release'], 'Use upgrade to select a new image.')
        config.update(ports(args, config))
        config['settings'] = settings(config['settings'], os.environ)
    stack = Stack(state, config)
    stack.verify_image()
    if args.action == 'backup':
        snapshot.backup(stack, args.backup, args.state_backup)
        return stack
    stack.mongo()
    if not initialized:
        stack.bootstrap()
    elif args.action == 'up' and config['release']['version'] != LEGACY:
        stack.maintenance('check-catalog')
    elif args.action in ('recover-owner', 'rotate-key'):
        require(config['release']['version'] != LEGACY, f'Upgrade to v{CURRENT} before maintenance.')
        stack.compose('stop', *reversed(stack.services))
        if args.action == 'recover-owner':
            stack.reset_owner()
        else:
            staged = state / 'encryption-key.next'
            if not staged.exists():
                write_private(staged, new_key())
            stack.maintenance('rotate-key')
            staged.replace(state / 'encryption-key')
            sync_directory(state)
    stack.start()
    write_json(manifest, stack.config)
    return stack


def run(state, args):
    if state.exists():
        require(args.action != 'restore', 'Restore requires a new state directory.')
        return existing(state, args)
    require(args.action in ('up', 'restore'), 'No installation exists at this state path.')
    if args.action == 'restore':
        stack = snapshot.restore(state, args, release(args))
        stack.start()
        return stack
    owner = owner_email(args.owner)
    config = dict(format=1, project=project_for(state), demo=args.demo, previous=None,
                  settings=settings({}, os.environ), **ports(args, {}))
    config['release'] = release(args)
    require(not Stack(state, config).has_volume(), 'An existing metadata volume requires its matching state.')
    initialize(state, owner, config, args.ca_file)
    args.archive = None  # The release is already verified and pinned in installation.json.
    return existing(state, args)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', nargs='?', default='up',
                        choices=('up', 'upgrade', 'rollback', 'backup', 'restore', 'recover-owner', 'rotate-key'))
    parser.add_argument('--owner', help='Primary owner email for first initialization')
    parser.add_argument('--state-dir', type=Path, default=Path.home() / '.local/share/mongo-looker-connector')
    parser.add_argument('--gateway-port', type=int)
    parser.add_argument('--console-port', type=int)
    parser.add_argument('--reporting-port', type=int)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--archive', type=Path, help='Release Docker archive, verified against SHA256SUMS')
    mode.add_argument('--demo', action='store_true', help='Build locally and install sample data')
    parser.add_argument('--checksums', type=Path, help='Trusted SHA256SUMS file beside the archive by default')
    parser.add_argument('--backup', type=Path, help='Database snapshot file')
    parser.add_argument('--state-backup', type=Path, help='Separate private installation state backup directory')
    parser.add_argument('--ca-file', type=Path, help='Additional PEM trust bundle for managed sources on first install')
    args = parser.parse_args()
    state = args.state_dir.expanduser().absolute()
    require(not state.is_symlink() and ':' not in str(state) and not state.resolve().is_relative_to(HERE.parents[1]),
            'Choose a private state directory outside the checkout.')
    require(not args.checksums or args.archive, 'Use --checksums with --archive.')
    require(not args.archive or args.action in ('up', 'upgrade', 'restore'), 'This action does not accept an archive.')
    require(args.action == 'up' or not (args.demo or args.owner or args.ca_file), 'Use these options only during installation.')
    require(not args.ca_file or not state.exists(), 'Supply --ca-file on first installation.')
    require(args.action in ('up', 'restore') or (args.gateway_port is None and args.reporting_port is None
                                                and (args.console_port is None or args.action == 'upgrade')),
            'Set ports on up or restore. Upgrade accepts only --console-port.')
    if args.action in ('backup', 'restore'):
        require(args.backup and args.state_backup, 'Specify both --backup FILE and --state-backup DIR.')
        paths = [state.resolve(), args.backup.resolve(), args.state_backup.resolve()]
        require(all(not p.is_relative_to(HERE.parents[1]) and
                    all(not p.is_relative_to(other) for j, other in enumerate(paths) if j != i)
                    for i, p in enumerate(paths)), 'Keep the state and both backup paths separate and outside the checkout.')
    else:
        require(not (args.backup or args.state_backup), 'Use backup paths with backup or restore.')
    os.umask(0o077)
    state.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    project = project_for(state)
    with (state.parent / ('.' + project + '.lock')).open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        stack = run(state, args)
    print(f"Private console http://localhost:{stack.config['console']}/")
    if stack.split:
        print(f"Reporting proxy http://127.0.0.1:{stack.config['reporting']}")
    else:
        print('Previous release is private only. The public reporting proxy is stopped.')
    print(f"Compose project {project} · v{stack.config['release']['version']}")
    for name in ('recovery-password', 'initial-owner-password'):
        if (state / name).is_file():
            print(f'Temporary password file {state / name}. Change it at sign-in, then remove the file.')
            break


if __name__ == '__main__':
    try:
        main()
    except ReleaseError as exc:
        raise SystemExit(str(exc)) from None
    except subprocess.CalledProcessError:
        raise SystemExit('Docker operation failed. Check service status before retrying.') from None
    except (OSError, ValueError, TypeError, KeyError) as exc:
        raise SystemExit(f'Installation failed ({type(exc).__name__}). Check paths, permissions and configuration.') from None
