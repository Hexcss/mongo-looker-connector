"""The catalog upgrade supports a single known cold snapshot patch transition."""
import unittest
from unittest.mock import patch

import snapshot


class CatalogTest(unittest.TestCase):
    def test_cold_backup_accepts_only_reviewed_patch_pair(self):
        for server, target, allow in [
                ('7.0.25', '7.0.50', True), ('7.0.50', '7.0.50', True),
                ('7.0.19', '7.0.50', False), ('7.0.50', '7.0.25', False)]:
            with self.subTest(server=server, target=target):
                class RunningCatalog:
                    services = ('console', 'gateway')
                    config = {'release': {'version': '0.12.0'}}
                    def has_volume(self):
                        return True
                    def compose(self, command, *args, **kwargs):
                        return 'mongo\nconsole\ngateway' if command == 'ps' else 'db version v' + server

                with patch.object(snapshot.catalog, 'SERVER', 'db version v' + target):
                    if allow:
                        self.assertEqual(snapshot.backup_preflight(RunningCatalog()), 'db version v' + server)
                    else:
                        with self.assertRaises(SystemExit):
                            snapshot.backup_preflight(RunningCatalog())
