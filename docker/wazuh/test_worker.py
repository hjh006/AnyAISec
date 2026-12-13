import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import worker


class WorkerTest(unittest.TestCase):
    def test_queue_must_be_readable_ordered_and_private(self):
        with tempfile.TemporaryDirectory() as d:
            queue = Path(d) / 'pending'
            with patch.object(worker, 'PENDING', queue):
                with self.assertRaises(FileNotFoundError):
                    worker.pending_files()
                queue.mkdir()
                self.assertEqual(worker.pending_files(), [])
                for index in range(51):
                    entry = queue / f'{50 - index:02}.json'
                    entry.write_text(json.dumps({'outcome': 'observed', 'observedAt': f'2026-11-30T01:50:{index:02}Z'}))
                    entry.chmod(0o600)
                files = worker.pending_files()
                self.assertEqual((len(files), files[0].name, files[-1].name), (50, '50.json', '01.json'))
                entry.chmod(0o644)
                with self.assertRaises(ValueError):
                    worker.pending_files()
                entry.chmod(0o600)
                entry.write_bytes(b'x' * 16385)
                with self.assertRaises(ValueError):
                    worker.pending_files()
                entry.unlink()
                entry.symlink_to(files[0])
                with self.assertRaises(OSError):
                    worker.pending_files()
