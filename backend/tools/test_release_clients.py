"""Exercise the offline compatibility check and reject missing or stale evidence."""

from contextlib import redirect_stdout
import io
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

import client_contracts as clients
from http_contracts import missing_boundaries


MODEL = "POST /api/v1/classification-delivery-agent/models/receipts"
SESSION = "GET /api/v1/workspaces/{slug}/overview"


class ClientTests(unittest.TestCase):
    def cli(self, *argv, expected=0):
        out = io.StringIO()
        with patch.object(sys, "argv", ["client_contracts", *argv]), redirect_stdout(out):
            if expected:
                with self.assertRaises(SystemExit) as err:
                    clients.main()
                self.assertEqual(err.exception.code, expected)
            else:
                clients.main()
        return out.getvalue()

    def test_profile_and_protocol_constraints(self):
        profiles = clients.client_profiles(clients.transitions())
        for service in ("api", "all", "ingest"):
            out = self.cli("--check", MODEL, "--service", service, "--protocol", "results-v2")
            self.assertTrue(out.startswith("supported " + MODEL))
        for flags in [("--protocol", "results-v1"), ("--protocol", "v1"), ("--service", "worker")]:
            self.cli("--check", MODEL, *flags, expected=1)
        self.cli("--service", "ingest", "--check", SESSION, expected=1)
        self.assertIn(clients.SESSION_ROLE, self.cli("--check", SESSION))
        for service, protocol in (("api", "SCIM 2.0"), ("all", "OIDC"), ("ingest", "results-v2")):
            rows = self.cli("--list", "--service", service, "--protocol", protocol).splitlines()
            expected = sorted(
                k
                for k, v in profiles.items()
                if protocol in v["protocols"] and (service != "ingest" or v["service"] == "ingest")
            )
            self.assertTrue(expected)
            self.assertEqual([r.split("\t")[0] for r in rows], expected)
        self.assertFalse(self.cli("--service", "worker", "--list", expected=1))

    def test_unknown_template_does_not_echo_values(self):
        for raw in [
            "GET /api/v1/session?unintended=private",
            "POST /api/v1/workspaces/private/overview",
            "GET /\nprivate",
        ]:
            out = self.cli("--check", MODEL, "--check", raw, expected=1)
            self.assertIn("supported " + MODEL, out)
            self.assertNotIn("private", out)

    def test_all_retired_and_conditional_paths_require_migration(self):
        manifest = clients.transitions()
        profiles = clients.client_profiles(manifest)
        for route, entry in manifest.items():
            with self.subTest(route=route):
                out = self.cli("--check", route, expected=1)
                self.assertTrue(out.startswith(str(entry["expectedStatus"]) + " "))
                self.assertIn(entry["replacement"] or entry["guidance"], out)
                if entry["replacement"]:
                    self.assertTrue(
                        clients.supported(profiles[entry["replacement"]], protocol=entry["minimumProtocol"])
                    )

    def test_ambiguous_or_incomplete_manifests_are_rejected(self):
        rows = list(clients.transitions().values())
        primary = rows[0]
        groups = json.loads(clients.CLIENTS.read_text())
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "manifest"
            for entries in (
                [],
                rows + [primary],
                [{**primary, "expectedStatus": 200}],
                [{**primary, "replacement": ""}],
                [primary, {**primary, "route": "GET /api/v1/legacy", "minimumProtocol": "unsupported"}],
            ):
                path.write_text(json.dumps(entries))
                with patch.object(clients, "REGISTRY", path), self.assertRaises(ValueError):
                    clients.transitions()
            for data in (
                groups + [groups[0]],
                [{**groups[0], "protocols": ["v1", "v1"]}],
                [{**groups[0], "protocols": ["invalid"]}],
            ):
                path.write_text(json.dumps(data))
                with patch.object(clients, "CLIENTS", path), self.assertRaises(ValueError):
                    clients.client_profiles({})
            path.write_text(SESSION + "\n" + SESSION + "\n")
            with patch.object(clients, "SESSIONS", path), self.assertRaises(ValueError):
                clients.client_profiles({})
            with self.assertRaisesRegex(ValueError, "missing migration target"):
                clients.client_profiles({"unused": {**primary, "replacement": "GET /api/v1/unavailable"}})

    def test_publication_rejects_drift_even_if_all_clients_build(self):
        old = clients.transitions()
        active = clients.client_profiles(old)
        stats = {}
        for k, p in active.items():
            code = "302" if k.endswith("/oidc/start") else "303" if k.endswith("/oidc/callback") else "200"
            stats[k] = {"Ingest": p["service"] == "ingest", "Status": {code: 1, "401": 1, "404": 1}}
        for k, p in old.items():
            stats[k] = {"Status": {str(p["expectedStatus"]): 1}}
        for info in stats.values():
            info["Hits"] = sum(info["Status"].values())
        self.assertEqual(clients.verify(stats), [])
        stats["GET /api/v1/session"]["Status"]["0"] = 1
        stats["GET /api/v1/session"]["Hits"] += 1
        self.assertEqual(clients.verify(stats), ["GET /api/v1/session has unaccounted HTTP responses"])
        stats[SESSION]["Status"].pop("404")
        stats[MODEL]["Ingest"] = False
        stats["GET /api/v1/unknown"] = {"Status": {"200": 1}}
        stats[next(k for k, p in old.items() if p["expectedStatus"] == 410)]["Status"]["200"] = 1
        del stats["GET /api/v1/session"]
        failures = "\n".join(clients.verify(stats))
        for condition in (
            "tenant isolation",
            "ingestion allowlist",
            "no client profile",
            "retired request",
            "no longer registered",
        ):
            self.assertIn(condition, failures)

    def test_unrelated_tenant_does_not_count_as_bad_input(self):
        write = "PUT /api/v1/workspaces/{slug}/resource"
        response = {"Status": {"401": 1, "403": 1, "404": 1, "200": 1}}
        self.assertTrue(missing_boundaries(write, response))
        response["Status"]["409"] = 1
        self.assertFalse(missing_boundaries(write, response))
        del response["Status"]["403"]
        self.assertEqual(missing_boundaries(write, response), ["insufficient role"])
