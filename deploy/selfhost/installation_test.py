"""Failure paths for the standalone installer. Docker integration lives in tests/selfhost_smoke.py."""

import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import init
import installation
import snapshot


class InstallerTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.state = self.root / 'private'
        self.config = dict(format=1, project=installation.project_for(self.state), demo=False,
                           gateway=8092, console=8091, previous=None, settings={},
                           release={'image': 'sha256:' + 'a' * 64, 'version': '0.13.0'})
        self.args = SimpleNamespace(action='up', demo=False, owner=None, archive=None,
                                    console_port=None, gateway_port=None,
                                    backup=self.root / 'snapshot.tar.gz', state_backup=self.root / 'vault')

    def provision(self):
        installation.initialize(self.state, 'owner@example.org', self.config, None)
        installation.write_private(self.state / 'initialized', '')
        return installation.Stack(self.state, self.config)

    def test_explicit_mode_and_private_state(self):
        with self.assertRaisesRegex(SystemExit, '--archive'):
            init.release(self.args)
        self.provision()
        self.assertFalse((self.state / 'reporter-password').exists())
        self.assertFalse((self.state / 'reporter-uri').exists())
        for path in self.state.iterdir():
            self.assertEqual(path.stat().st_mode & 0o077, 0)
        self.state.chmod(0o750)
        with self.assertRaisesRegex(SystemExit, 'private'):
            init.existing(self.state, self.args)

    def test_reject_invalid_settings_before_touching_docker(self):
        for updates in ({'MLC_LOOKER_CONNECTOR_ID': 'one-sided'},
                        {'MLC_LOOKER_CONNECTOR_ID': 'connector', 'MLC_LOOKER_GATEWAY_ORIGIN': 'http://example.org'},
                        {'MLC_MCP_ORIGIN': 'https://example.org/mcp'}):
            with self.assertRaises(SystemExit):
                installation.settings({}, updates)
        self.args.gateway_port = 8091
        with self.assertRaises(SystemExit):
            installation.ports(self.args, {})

    def test_refuse_missing_volume_or_moved_state(self):
        stack = self.provision()
        with patch.object(stack, 'has_volume', return_value=False), patch.object(stack, 'compose') as compose:
            with self.assertRaisesRegex(SystemExit, 'volume is missing'):
                stack.mongo()
            compose.assert_not_called()
        with self.assertRaisesRegex(SystemExit, 'state path'):
            installation.Stack(self.root / 'other', self.config)

    def test_block_startup_until_pending_maintenance_finishes(self):
        self.provision()
        for marker in ('pending.json', 'restoring', 'encryption-key.next'):
            path = self.state / marker
            path.touch()
            with patch.object(installation.Stack, 'start') as start, self.assertRaises(SystemExit):
                init.existing(self.state, self.args)
            start.assert_not_called()
            path.unlink()

    def test_failed_upgrade_preflight_does_not_replace_running_release(self):
        self.config['release']['version'] = '0.12.0'
        self.provision()
        self.args.action = 'upgrade'
        candidate = {'version': '0.13.0', 'image': 'sha256:' + 'b' * 64}
        with patch.object(init, 'release', return_value=candidate), patch.object(init, 'Stack') as stack:
            stack.return_value.maintenance.side_effect = RuntimeError('invalid key')
            with self.assertRaisesRegex(RuntimeError, 'invalid key'):
                init.transition(self.state, self.config, self.args)
            stack.return_value.start.assert_not_called()
        self.assertFalse((self.state / 'pending.json').exists())
        self.assertEqual(json.loads((self.state / 'installation.json').read_text()), self.config)

    def test_snapshot_pair_checks_before_creating_a_volume(self):
        stack = self.provision()
        with patch.object(snapshot, 'backup_preflight', return_value='db version v7.0.1'), \
                patch.object(stack, 'mongo'), patch.object(stack, 'compose'), \
                patch.object(stack, 'start'), patch.object(snapshot, 'stop_database'), patch.object(snapshot, 'transfer'):
            snapshot.backup(stack, self.args.backup, self.args.state_backup)
            with self.assertRaisesRegex(SystemExit, 'two new'):
                snapshot.backup(stack, self.args.backup, self.args.state_backup)
        self.assertFalse((self.args.state_backup / 'initial-owner-password').exists())
        target = self.root / 'new-host'
        self.args.backup.write_bytes(b'wrong snapshot')
        with self.assertRaisesRegex(SystemExit, 'does not match'):
            snapshot.restore(target, self.args, self.config['release'])
        self.args.backup.write_bytes(b'')
        installation.write_private(self.args.state_backup / 'encryption-key', installation.new_key())
        with self.assertRaisesRegex(SystemExit, 'state checksum'):
            snapshot.restore(target, self.args, self.config['release'])
        self.assertFalse(target.exists())

    def test_backup_restarts_services_after_transfer_failure(self):
        stack = self.provision()
        with patch('sys.stderr'), patch.object(snapshot, 'backup_preflight'), \
                patch.object(stack, 'mongo'), patch.object(stack, 'compose'), \
                patch.object(stack, 'start') as start, patch.object(snapshot, 'stop_database'), \
                patch.object(snapshot, 'transfer', side_effect=OSError):
            with self.assertRaises(OSError):
                snapshot.backup(stack, self.args.backup, self.args.state_backup)
            start.assert_called_once()
        self.assertFalse((self.args.state_backup / 'snapshot.json').exists())

    def test_backup_rejects_forced_database_shutdown_and_restarts(self):
        stack = self.provision()
        with patch.object(snapshot, 'backup_preflight'), patch.object(stack, 'mongo'), \
                patch.object(stack, 'compose', return_value='test-container'), \
                patch.object(snapshot, 'docker', return_value='exited 137'), \
                patch.object(stack, 'start') as start, patch.object(snapshot, 'transfer') as transfer, \
                patch('sys.stderr') as errors, self.assertRaisesRegex(SystemExit, 'did not stop cleanly'):
            snapshot.backup(stack, self.args.backup, self.args.state_backup)
        start.assert_called_once()
        transfer.assert_not_called()
        errors.write.assert_any_call('Backup failed during database shutdown.')
        self.assertFalse((self.args.state_backup / 'snapshot.json').exists())

    def test_backup_refuses_offline_stack_or_different_mongo_version(self):
        stack = self.provision()
        with patch('sys.stderr'), patch.object(stack, 'compose', return_value='mongo') as compose:
            with self.assertRaisesRegex(SystemExit, 'Start all three'):
                snapshot.backup(stack, self.args.backup, self.args.state_backup)
            self.assertEqual(compose.call_count, 1)
        with patch('sys.stderr'), patch.object(stack, 'has_volume', return_value=True), \
                patch.object(stack, 'compose', side_effect=['mongo\nconsole\ngateway', 'db version v7.0.1']), \
                patch.object(snapshot, 'docker', return_value='db version v7.0.2'):
            with self.assertRaisesRegex(SystemExit, 'same MongoDB version'):
                snapshot.backup(stack, self.args.backup, self.args.state_backup)
        self.assertFalse(self.args.backup.exists())

    def test_partial_stop_resumes_services(self):
        stack = self.provision()
        with patch('sys.stderr'), patch.object(snapshot, 'backup_preflight'), patch.object(stack, 'mongo'), \
                patch.object(stack, 'compose', side_effect=OSError), patch.object(stack, 'start') as start:
            with self.assertRaises(OSError):
                snapshot.backup(stack, self.args.backup, self.args.state_backup)
            start.assert_called_once()

    def test_adopt_running_legacy_services(self):
        image = 'sha256:' + 'd' * 64
        gateway = {'Image': image, 'Config': {'Env': ['MLC_LOOKER_CONNECTOR_ID=fixture-connector',
                    'MLC_LOOKER_GATEWAY_ORIGIN=https://reports.example.org', 'OTHER=ignored']},
                   'NetworkSettings': {'Ports': {'8080/tcp': [{'HostIp': '127.0.0.1', 'HostPort': '9102'}]}}}
        console = {'Image': image, 'Config': {'Env': ['MLC_TRUSTED_PROXY_IP=127.0.0.1']},
                   'NetworkSettings': {'Ports': {'8080/tcp': [{'HostIp': '127.0.0.1', 'HostPort': '9101'}]}}}
        with patch.object(init, 'docker', side_effect=['g', json.dumps([gateway]), 'c', json.dumps([console])]), \
                patch.object(init, 'wait_ready') as wait:
            config = init.legacy_config(self.state)
            wait.assert_called_once_with('http://127.0.0.1:9102/version', '0.12.0')
            self.assertEqual((config['gateway'], config['console']), (9102, 9101))
            self.assertEqual(config['settings']['MLC_LOOKER_CONNECTOR_ID'], 'fixture-connector')
            self.assertEqual(config['settings']['MLC_TRUSTED_PROXY_IP'], '127.0.0.1')
            self.assertNotIn('OTHER', config['settings'])
        console['Image'] = 'sha256:' + 'e' * 64
        with patch.object(init, 'docker', side_effect=['g', json.dumps([gateway]), 'c', json.dumps([console])]):
            with self.assertRaisesRegex(SystemExit, 'same release image'):
                init.legacy_config(self.state)


if __name__ == '__main__':
    unittest.main()
