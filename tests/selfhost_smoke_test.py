"""Regression tests for the disposable standalone installation harness."""
from contextlib import ExitStack
import errno
from pathlib import Path
import socket
import subprocess
import unittest
from unittest.mock import patch

from selfhost_smoke import Installation


class FixtureTests(unittest.TestCase):
    def test_source_and_restore_ports_stay_reserved_until_each_installer_runs(self):
        with patch.object(Installation, 'down'), ExitStack() as cleanup:
            source = Installation(Path('source'), cleanup)
            copy = Installation(Path('copy'), cleanup)
            ports = [s for fixture in (source, copy) for s in (fixture.gateway, fixture.console, fixture.reporting)]
            self.assertEqual(len(set(ports)), 6)
            for port in ports:
                with socket.socket() as other, self.assertRaises(OSError) as exc:
                    other.bind(('127.0.0.1', port))
                self.assertEqual(exc.exception.errno, errno.EADDRINUSE)
            with patch('subprocess.run', return_value=subprocess.CompletedProcess([], 0, '', '')):
                source.run('up')
            for port in ports[:3]:
                with socket.socket() as other:
                    other.bind(('127.0.0.1', port))
            with socket.socket() as other, self.assertRaises(OSError):
                other.bind(('127.0.0.1', copy.console))

    def test_failure_diagnostic_names_port_conflict_without_dumping_stderr(self):
        with patch.object(Installation, 'down'), ExitStack() as cleanup:
            copy = Installation(Path('copy'), cleanup)
            error = f'{copy.project}-console-1 failed: address already in use [sensitive]'
            with patch('subprocess.run', return_value=subprocess.CompletedProcess([], 1, '', error)):
                with self.assertRaisesRegex(RuntimeError, 'console, port conflict') as exc:
                    copy.run('restore')
                self.assertNotIn('sensitive', str(exc.exception))


if __name__ == '__main__':
    unittest.main()
