"""Deterministic release guard regressions. The full drill also tests real PostgreSQL."""

import hashlib
import json
import os
import subprocess
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch

from drill_cluster import DrillError, migration_files, validated_facts
import release_gate


class RestoreTests(unittest.TestCase):
    def ledger(self, files, *, memberships=2, owners=2):
        digest = hashlib.sha256("\n".join(files).encode("ascii")).hexdigest()
        return f"2|{memberships}|{owners}|{len(files)}|{digest}"

    def test_exact_historical_prefix(self):
        for prefix in (1, 5, 124, len(migration_files())):
            files = [p.name for p in migration_files()[:prefix]]
            facts = validated_facts(self.ledger(files))
            self.assertEqual((facts["latest"], facts["migrations"]), (files[-1], prefix))

    def test_swapped_unknown_missing_or_future_versions(self):
        files = [p.name for p in migration_files()]
        for wrong in (
            [],
            files[:4] + files[5:],
            [files[0], "002_unequal.sql"] + files[2:],
            [files[0]] + files,
            files + ["999_future.sql"],
        ):
            with self.subTest(versions=len(wrong)), self.assertRaises(DrillError):
                validated_facts(self.ledger(wrong))

    def test_owner_per_workspace(self):
        files = [migration_files()[0].name]
        with self.assertRaisesRegex(DrillError, "owner"):
            validated_facts(self.ledger(files, memberships=200, owners=1))
        with self.assertRaisesRegex(DrillError, "incomplete"):
            validated_facts("0|0|0|0|")

    @patch("release_gate.Cluster")
    def test_reject_archive_before_opening_cluster(self, cluster):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "archive"
            path.write_bytes(b"PGDMP123")
            for sha, when, reason in (
                ("z", 0, "SHA-256"),
                ("a" * 64, 0, "digest"),
                ("a" * 64, -86401, "timestamp"),
                ("a" * 64, 86400, "timestamp"),
            ):
                with self.subTest(reason=reason), self.assertRaisesRegex(DrillError, reason):
                    os.utime(path, (time.time(), time.time() + when))
                    release_gate.restore_probe(path, sha, 24, 2, 60, "postgres:18")
            path.write_bytes(b"plaintext")
            with self.assertRaisesRegex(DrillError, "custom archive"):
                release_gate.restore_probe(path, "a" * 64, 24, 2, 60, "postgres:18")
            cluster.assert_not_called()

    @patch("release_gate.Cluster")
    def test_expect_exact_backup_version(self, cluster):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "archive"
            path.write_bytes(b"PGDMP123")
            sha = hashlib.sha256(path.read_bytes()).hexdigest()
            cluster.return_value.__enter__.return_value.facts.return_value = {"latest": "001_initial.sql"}
            with self.assertRaisesRegex(DrillError, "version"):
                release_gate.restore_probe(path, sha, 24, 2, 60, "postgres:18", "126_node_registrations.sql")

    @patch("release_gate.subprocess.run")
    def test_refuse_wrong_pin_before_execution_or_database_access(self, run):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "approved"
            path.write_bytes(b"changed")
            for pin in ("z" * 64, "", "0" * 64):
                with self.assertRaises(DrillError):
                    release_gate.service(path, "api", key=pin, dsn="private", nonce="1" * 64)
        run.assert_not_called()

    @patch("release_gate.subprocess.run")
    def test_only_ephemeral_comparisons_accepted(self, run):
        valid = {"target": "a" * 64, "population": "b" * 64}
        for data in (
            {},
            "private",
            dict(valid, raw="private"),
            dict(valid, target=""),
            dict(valid, population=1),
        ):
            run.return_value = subprocess.CompletedProcess([], 0, json.dumps(data).encode(), b"")
            with self.assertRaisesRegex(DrillError, "invalid database comparison") as caught:
                release_gate.service("/srv/approved", "worker", dsn="private", nonce="3" * 64)
            self.assertNotIn("private", str(caught.exception))
        run.return_value = subprocess.CompletedProcess([], 0, json.dumps(valid).encode(), b"")
        self.assertEqual(
            release_gate.service("/srv/approved", "worker", dsn="private", nonce="3" * 64), valid
        )
        self.assertNotIn("private", str(run.call_args.args))
        self.assertIn("check-release-database", run.call_args.args[0])

    @patch("release_gate.subprocess.run")
    def test_unexpected_release_fields_never_enter_operator_report(self, run):
        info = dict(format=1, executable="b" * 64, schema="c" * 64, latest="001_initial.sql", migrations=1)
        for invalid in (
            dict(info, dsn="private"),
            dict(info, format=True),
            dict(info, migrations=False),
            dict(info, latest="private"),
        ):
            run.return_value = subprocess.CompletedProcess([], 0, json.dumps(invalid).encode(), b"")
            with self.assertRaisesRegex(DrillError, "fingerprints"):
                release_gate.service("/srv/approved", "worker")

    @patch("release_gate.subprocess.run")
    def test_failure_reports_only_required_privileges(self, run):
        missing = (
            "plume.ai_verification_plans.receipt_due_at UPDATE, plume.security_work_items.id sequence USAGE"
        )
        run.return_value = subprocess.CompletedProcess([], 1, b"", f"secret:[redacted] {missing}".encode())
        with patch.dict(os.environ, {"SCARLET_GATE_WORKER_DSN": "must-not-inherit"}):
            with self.assertRaises(DrillError) as caught:
                release_gate.service("/srv/approved", "ingest", dsn="mock")
        self.assertEqual(str(caught.exception), f"ingest lacks {missing}")
        self.assertNotIn("SCARLET_GATE_WORKER_DSN", run.call_args.kwargs["env"])


if __name__ == "__main__":
    unittest.main()
