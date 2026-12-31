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
                           gateway=8092, console=8093, reporting=8091, previous=None, settings={},
                           release={'image': 'sha256:' + 'a' * 64, 'version': '1.0.0-rc.4'})
        self.args = SimpleNamespace(action='up', demo=False, owner=None, archive=None,
                                    console_port=None, gateway_port=None, reporting_port=None,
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

    def test_public_port_is_never_promoted_to_private_after_migration(self):
        self.assertEqual(installation.ports(self.args, {}), {'gateway': 8092, 'console': 8093, 'reporting': 8091})
        legacy = {'gateway': 9102, 'console': 9101}
        split = installation.ports(self.args, legacy)
        self.assertEqual(split, {'gateway': 9102, 'console': 8093, 'reporting': 9101})
        self.args.reporting_port = 9104
        moved = installation.ports(self.args, split)
        for config in (legacy, split, moved):
            with self.subTest(config=config):
                self.args.console_port = 9101
                with self.assertRaises(SystemExit):
                    installation.ports(self.args, config)
                self.args.console_port = None
                self.args.gateway_port = 9101
                with self.assertRaises(SystemExit):
                    installation.ports(self.args, config)
                self.args.gateway_port = None

    def test_custom_legacy_port_survives_upgrade_and_rollback_as_reporting_only(self):
        self.provision()
        old = {'version': '0.16.1', 'image': 'sha256:' + 'b' * 64}
        before = dict(self.config, release=old, console=9191)
        del before['reporting']
        installation.write_json(self.state / 'installation.json', before)
        self.args.action = 'upgrade'
        self.args.console_port = 9193
        with patch.object(init, 'release', return_value=self.config['release']), \
                patch.object(installation.Stack, 'verify_image'), patch.object(installation.Stack, 'compose'), \
                patch.object(installation.Stack, 'mongo'), patch.object(installation.Stack, 'maintenance'), \
                patch.object(installation.Stack, 'start'):
            upgraded = init.existing(self.state, self.args)
            self.assertEqual(upgraded.config['console'], 9193)
            self.assertEqual(upgraded.config['reporting'], 9191)
            self.args.action, self.args.console_port = 'rollback', None
            rolled_back = init.existing(self.state, self.args)
            self.assertEqual(rolled_back.config['console'], 9193)
            self.assertEqual(rolled_back.config['reporting'], 9191)
            self.assertEqual(rolled_back.config['release'], old)

    def test_block_startup_until_pending_maintenance_finishes(self):
        self.provision()
        for marker in ('pending.json', 'restoring', 'encryption-key.next'):
            path = self.state / marker
            path.touch()
            with patch.object(installation.Stack, 'start') as start, self.assertRaises(SystemExit):
                init.existing(self.state, self.args)
            start.assert_not_called()
            path.unlink()

    def test_current_installer_matches_release(self):
        self.assertEqual(installation.CURRENT, (installation.HERE.parents[1] / 'VERSION').read_text().strip())
        self.assertEqual(self.config['release']['version'], installation.CURRENT)

    def test_upgrade_and_rollback_preserve_the_exact_source_release(self):
        self.provision()
        candidate = self.config['release']
        self.args.checksums = None
        split_versions = ('0.17.0', '1.0.0-rc.1', '1.0.0-rc.2', '1.0.0-rc.3')
        for version in ('0.12.0', '0.13.0', '0.14.0', '0.15.0', '0.16.0', '0.16.1', *split_versions):
            with self.subTest(version=version), patch.object(init, 'load_release', return_value=(
                    candidate['image'], candidate['version'])), patch.object(installation.Stack, 'verify_image'), \
                    patch.object(installation.Stack, 'compose'), patch.object(installation.Stack, 'mongo'), \
                    patch.object(installation.Stack, 'maintenance') as maintenance, patch.object(installation.Stack, 'start'):
                old = {'version': version, 'image': 'sha256:' + 'b' * 64}
                original = dict(self.config, release=old)
                installation.write_json(self.state / 'installation.json', original)
                self.args.action = 'upgrade'
                self.args.archive = self.root / 'release.tar.gz'
                upgraded = init.existing(self.state, self.args)
                self.assertEqual(upgraded.config, dict(original, release=candidate, previous=old))
                self.assertIn('reporting', upgraded.services)
                self.args.action = 'rollback'
                self.args.archive = None
                rolled_back = init.existing(self.state, self.args)
                self.assertEqual(rolled_back.config, original)
                self.assertEqual('reporting' in rolled_back.services, version in split_versions)
                self.assertFalse((self.state / 'pending.json').exists())
                self.assertEqual(maintenance.call_count, 2)

    def test_same_version_catalog_upgrade_requires_the_replacement_image(self):
        stack = self.provision()
        old, patched = ('sha256:' + letter * 64 for letter in 'ab')
        # Both server builds report 7.0.50. Only the image ID distinguishes the security update.
        for actual in (patched, old):
            with self.subTest(actual=actual), patch.object(stack, 'has_volume', return_value=True), \
                    patch.object(stack, 'compose', side_effect=[
                        'db version v7.0.50', 'old', None, None, 'new']) as compose, \
                    patch.object(installation.catalog, 'image_id', return_value=patched), \
                    patch.object(installation, 'docker', side_effect=[old, actual]), \
                    patch.object(snapshot, 'stop_database') as stop:
                if actual == patched:
                    stack.mongo(upgrade=True)
                else:
                    with self.assertRaisesRegex(SystemExit, 'catalog image'):
                        stack.mongo(upgrade=True)
                stop.assert_called_once_with(stack)
                compose.assert_any_call('stop', 'reporting', 'console', 'gateway')
                compose.assert_any_call('up', '--wait', '-d', '--no-deps', 'mongo')

    def test_retry_reuses_running_patched_catalog(self):
        stack = self.provision()
        patched = 'sha256:' + 'b' * 64
        with patch.object(stack, 'has_volume', return_value=True), \
                patch.object(stack, 'compose', side_effect=['db version v7.0.50', 'new']), \
                patch.object(installation.catalog, 'image_id', return_value=patched), \
                patch.object(installation, 'docker', return_value=patched), \
                patch.object(snapshot, 'stop_database') as stop:
            stack.mongo(upgrade=True)
            stop.assert_not_called()

    def test_backup_previous_release_and_restore_on_current(self):
        candidate = self.config['release']
        self.config['release'] = {'version': '0.13.0', 'image': 'sha256:' + 'c' * 64}
        self.config['console'] = 9011
        del self.config['reporting']
        stack = self.provision()
        target = self.root / 'restored'
        version = 'db version v7.0.25'
        with patch.object(stack, 'has_volume', return_value=True), \
                patch.object(stack, 'compose', side_effect=['mongo\nconsole\ngateway', version, None]), \
                patch.object(stack, 'maintenance') as maintenance, patch.object(stack, 'start'), \
                patch.object(stack, 'mongo'), patch.object(snapshot, 'stop_database'), patch.object(snapshot, 'transfer'):
            snapshot.backup(stack, self.args.backup, self.args.state_backup)
            maintenance.assert_called_once_with('check-catalog')
        with patch.object(installation.Stack, 'compose'), patch.object(installation.Stack, 'mongo'), \
                patch.object(installation.Stack, 'has_volume', return_value=False), patch.object(snapshot, 'transfer'), \
                patch.object(installation.Stack, 'maintenance') as maintenance, patch.object(installation.Stack, 'reset_owner') as reset:
            restored = snapshot.restore(target, self.args, candidate)
            self.assertEqual(restored.config['release'], candidate)
            self.assertEqual(restored.config['reporting'], 9011)
            self.assertEqual(restored.config['console'], 8093)
            self.assertIsNone(restored.config['previous'])
            maintenance.assert_called_once_with('check-catalog')
            reset.assert_called_once_with(restored=True)

    def test_failed_upgrade_preflight_does_not_replace_running_release(self):
        candidate = self.config['release']
        self.config['release'] = {'version': '0.12.0', 'image': 'sha256:' + 'b' * 64}
        self.provision()
        self.args.action = 'upgrade'
        with patch.object(init, 'release', return_value=candidate), patch.object(init, 'Stack') as stack:
            stack.return_value.maintenance.side_effect = RuntimeError('invalid key')
            with self.assertRaisesRegex(RuntimeError, 'invalid key'):
                init.transition(self.state, self.config, self.args)
            stack.return_value.start.assert_not_called()
        self.assertFalse((self.state / 'pending.json').exists())
        self.assertEqual(json.loads((self.state / 'installation.json').read_text()), self.config)

    def test_snapshot_pair_checks_before_creating_a_volume(self):
        stack = self.provision()
        with patch.object(snapshot, 'backup_preflight', return_value='db version v7.0.50'), \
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
            with self.assertRaisesRegex(SystemExit, 'Start all'):
                snapshot.backup(stack, self.args.backup, self.args.state_backup)
            self.assertEqual(compose.call_count, 1)
        with patch('sys.stderr'), patch.object(stack, 'has_volume', return_value=True), \
                patch.object(stack, 'compose', side_effect=['mongo\nconsole\ngateway\nreporting', 'db version v7.0.2']):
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
