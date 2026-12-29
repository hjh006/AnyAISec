"""Rehearse an upgrade and service degradation using only newly created local fixtures."""

import argparse
import concurrent.futures
from datetime import datetime, timezone
import hashlib
import http.client
import json
import math
import os
from pathlib import Path
import random
import secrets
import socket
import subprocess
import sys
import tempfile
import threading
import time

from drill_cluster import Cluster, DrillError, MIGRATIONS, ROOT, grants, require, sha256_stream
import release_gate

ROLES = ("api", "ingest", "worker")
TENANTS = ("drill-a", "drill-b")
OPERATIONS = ("intake", "authorization", "receipt", "report", "replay")
EVIDENCE_TABLES = (
    "ai_verification_plans",
    "ai_verification_runs",
    "ai_verification_graphs",
    "operations_security_events",
    "ai_gateway_reservations",
    "structured_results",
    "ai_gateway_request_claims",
    "ai_verification_exports",
    "security_work_items",
    "security_work_events",
    "ai_defense_cases",
)
VERIFY = "/ai-security/continuous-verification"


def timestamp():
    return datetime.now(tz=timezone.utc).isoformat(timespec="microseconds").replace("+00:00", "Z")


def sha256(value):
    return hashlib.sha256(value.encode()).hexdigest()


def eventually(probe, timeout, reason):
    start = time.monotonic()
    while not probe():
        require(time.monotonic() - start < timeout, reason)
        time.sleep(0.08)
    return round((time.monotonic() - start) * 1000, 2)


def baseline(pg):
    pg.create("pilot")
    migrations = [p for p in sorted(MIGRATIONS.glob("*.sql")) if int(p.name[:3]) <= 126]
    require(migrations[-1].name == "126_node_registrations.sql", "126 baseline unavailable")
    sql = """BEGIN;
        CREATE SCHEMA plume;
        CREATE TABLE plume.schema_migrations(version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now());
    """
    for path in migrations:
        sql += path.read_text(encoding="utf-8") + "\n"
        sql += f"INSERT INTO plume.schema_migrations(version) VALUES('{path.name}');\n"
    pg.sql("pilot", sql + "COMMIT;", what="build schema 126 from historical migrations")


class Lab:
    def __init__(self, pg, server, web, temp):
        self.pg, self.binary, self.web, self.temp = pg, str(server.resolve()), str(web.resolve()), Path(temp)
        self.users = {t: secrets.token_hex(24) + "sT4!" for t in TENANTS}
        self.passwords = {k: secrets.token_hex(32) for k in ROLES}
        self.metrics = secrets.token_hex(32)
        self.nodes = {}
        self.binaries = dict.fromkeys(ROLES, self.binary)
        self.dsns = {k: pg.dsn("pilot", "drill_" + k, p) for k, p in self.passwords.items()}
        self.proc, self.ports, self.cookies, self.sources, self.tokens, self.reports, self.pins = (
            {},
            {},
            {},
            {},
            {},
            {},
            {},
        )
        self.capacity_env = {}
        self.referrals = {}
        self.report = {"format": 1, "startedAt": timestamp(), "scope": "synthetic-loopback-postgresql18"}

    def env(self, role, **override):
        return {
            "PATH": os.environ.get("PATH", ""),
            "SCARLET_DB_DSN": self.dsns[role] if role else self.pg.dsn("pilot"),
            "SCARLET_SERVICE_ROLE": role or "all",
            "SCARLET_REQUIRE_RUNTIME_ROLE": "1",
            "SCARLET_CAPACITY_TOKEN": self.metrics,
            **self.capacity_env,
            **self.pins,
            **override,
        }

    def command(self, mode, role=None, expect=None, **override):
        cmd = [self.binary, "-mode", mode, "-allow-insecure-loopback"]
        if mode == "serve":
            cmd += ["-addr", "127.0.0.1:0"]
        try:
            p = subprocess.run(
                cmd,
                env=self.env(role, **override),
                stdin=subprocess.DEVNULL,
                capture_output=True,
                timeout=9 if mode == "serve" else 60,
            )
        except subprocess.TimeoutExpired:
            raise DrillError(f"unexpected {mode} startup or timeout") from None
        if expect:
            require(
                p.returncode and expect in p.stderr.decode(errors="replace"),
                f"{role} did not reject {expect}",
            )
        else:
            require(p.returncode == 0, f"{mode} failed for {role or 'deployment'}")

    def verify_release_target(self, archive, digest):
        """Negative controls on this disposable cluster only. No traffic is live yet."""

        def must_fail(dsns, expected):
            try:
                release_gate.check(
                    self.binaries, dsns, self.web, archive, digest, 2, loopback=True, image=self.pg.image
                )
            except DrillError as err:
                require(expected in str(err), "wrong release rejection: " + str(err))
                return
            raise DrillError("release checks missed " + expected)

        # A byte-identical copy with the same privileges is still the wrong target.
        self.pg.sql("postgres", "CREATE DATABASE other_primary TEMPLATE pilot;")
        clone = self.pg.dsn("other_primary", "drill_worker", self.passwords["worker"])
        must_fail(dict(self.dsns, worker=clone), "did not reach the same database primary")
        self.pg.sql("pilot", "ALTER ROLE drill_worker IN DATABASE pilot SET default_transaction_read_only=on")
        must_fail(self.dsns, "writable primary")
        self.pg.sql("pilot", "ALTER ROLE drill_worker IN DATABASE pilot RESET default_transaction_read_only")
        self.pg.sql("pilot", "INSERT INTO plume.schema_migrations(version) VALUES ('999_unknown.sql')")
        must_fail(self.dsns, "migration ledger differs")
        self.pg.sql("pilot", "DELETE FROM plume.schema_migrations WHERE version='999_unknown.sql'")
        # The same row counts, a valid owner per workspace and a changed owner mapping.
        swap = """UPDATE plume.memberships m SET user_id=(SELECT id FROM plume.users u
                 WHERE u.username IN ('drill-a','drill-b') AND u.id!=m.user_id)
                 WHERE m.role='owner'"""
        self.pg.sql("pilot", swap)
        must_fail(self.dsns, "membership roles changed")
        self.pg.sql("pilot", swap)

    def setup(self):
        baseline(self.pg)
        for slug, pw in self.users.items():
            self.command(
                "bootstrap",
                SCARLET_BOOTSTRAP_USER=slug,
                SCARLET_BOOTSTRAP_PASSWORD=pw,
                SCARLET_BOOTSTRAP_WORKSPACE=slug,
                SCARLET_BOOTSTRAP_WORKSPACE_NAME=slug,
            )
        before = self.pg.facts("pilot")
        for role, pw in self.passwords.items():
            self.pg.sql(
                "pilot",
                f"CREATE ROLE drill_{role} LOGIN PASSWORD '{pw}';",
                what="create disposable service role",
            )
            grants(self.pg, "pilot", role, legacy=True)
            self.command("serve", role, "required database migrations")
        archive = self.temp / "pre.dump"
        self.pg.dump("pilot", archive)
        with open(archive, "rb") as inp:
            digest = sha256_stream(inp)
        preview = release_gate.restore_probe(archive, digest, 24, 2, 600, self.pg.image, before["latest"])
        require(all(preview[k] == before[k] for k in before), "pre-upgrade backup changed evidence")
        self.command("migrate")
        self.command("migrate")
        after = self.pg.facts("pilot")
        require(
            before["workspaces"] == 2 == after["workspaces"]
            and before["memberships"] == 2 == after["memberships"],
            "historical memberships changed during migration",
        )
        for role in ROLES:
            self.command("serve", role, "plume.ai_verification_plans")
            grants(self.pg, "pilot", role)
            self.command("check-runtime-role", role)
            # Ingest queues follow-up on receipts and opens cross-channel
            # findings. It cannot write a verification run or export a graph.
            relation = "security_work_items" if role == "ingest" else "ai_verification_runs"
            self.pg.sql(
                "pilot", f"REVOKE USAGE, SELECT ON SEQUENCE plume.{relation}_id_seq FROM drill_{role}"
            )
            self.command("serve", role, f"plume.{relation}.id sequence USAGE")
            self.pg.sql("pilot", f"GRANT USAGE ON SEQUENCE plume.{relation}_id_seq TO drill_{role}")
            self.pg.sql("pilot", f"REVOKE INSERT ON plume.{relation} FROM drill_{role}")
            self.command("serve", role, f"plume.{relation} INSERT")
            grants(self.pg, "pilot", role)
        self.pg.sql("pilot", "REVOKE UPDATE(receipt_due_at) ON plume.ai_verification_plans FROM drill_ingest")
        try:
            release_gate.service(self.binaries["ingest"], "ingest", dsn=self.dsns["ingest"], loopback=True)
        except DrillError as error:
            require(
                "plume.ai_verification_plans.receipt_due_at UPDATE" in str(error),
                "column fault not diagnosed",
            )
        else:
            raise DrillError("ingest accepted a missing recheck grant")
        grants(self.pg, "pilot", "ingest")
        self.command("serve", "worker", "server binary differs", SCARLET_SERVER_SHA256="f" * 64)
        self.verify_release_target(archive, digest)
        info = release_gate.check(
            self.binaries, self.dsns, self.web, archive, digest, 2, loopback=True, image=self.pg.image
        )
        self.pins = info["pins"]
        self.report["upgrade"] = {
            "before": before,
            "preUpgradeRestore": preview,
            "after": after,
            "gate": info,
            "denied": [
                "old_schema",
                "before_regrant",
                "missing_sequence",
                "missing_table_grant",
                "missing_column_grant",
                "wrong_binary",
                "different_primary",
                "read_only_role",
                "unexpected_migration",
                "swapped_workspaces_owners",
            ],
        }
        print("Historical upgrade, grant rejection cases and restore verified", file=sys.stderr, flush=True)

    def stop(self, role, crash=False):
        proc = self.proc.pop(role, None)
        if proc is not None and proc.poll() is None:
            proc.kill() if crash else proc.terminate()
            try:
                proc.wait(timeout=8)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=5)

    def close(self):
        for role in list(self.proc):
            self.stop(role)

    def start(self, role):
        require(role not in self.proc, "already running")
        if not self.ports.get(role):
            with socket.socket() as sock:
                sock.bind(("127.0.0.1", 0))
                self.ports[role] = sock.getsockname()[1]
        host = f"127.0.0.1:{self.ports[role]}"
        args = [self.binary, "-allow-insecure-loopback", "-addr", host]
        if role == "api":
            args += ["-web", self.web]
        env = self.env(role, SCARLET_ORIGIN="http://" + host)
        with open(self.temp / (role + ".log"), "ab") as out:
            self.proc[role] = subprocess.Popen(
                args, env=env, stdin=subprocess.DEVNULL, stdout=out, stderr=out
            )

        def ready():
            require(self.proc[role].poll() is None, f"{role} exited at startup")
            try:
                return self.request(role, "GET", "/readyz")[0] == 204
            except (OSError, http.client.HTTPException):
                return False

        return eventually(ready, 15, f"{role} did not become ready")

    def request(self, role, method, path, body=None, *, token=None, cookie=None, extra=None):
        conn = http.client.HTTPConnection("127.0.0.1", self.ports[role], timeout=12)
        headers = dict(extra or {})
        if cookie or path == "/api/v1/session":
            headers["Origin"] = f"http://127.0.0.1:{self.ports[role]}"
        if cookie:
            headers["Cookie"] = cookie
        if token:
            headers["Authorization"] = "Bearer " + token
        if body is not None:
            body = json.dumps(body, separators=(",", ":")).encode()
            headers["Content-Type"] = "application/json"
        try:
            conn.request(method, path, body, headers)
            resp = conn.getresponse()
            raw = resp.read(4 << 20)
            if resp.headers.get_content_type() == "application/json" and raw:
                return resp.status, json.loads(raw), resp.headers
            return resp.status, raw, resp.headers
        finally:
            conn.close()

    def api(self, slug, method, path, body=None, want=200, *, actor=None):
        status, out, _ = self.request(
            "api", method, "/api/v1/workspaces/" + slug + path, body, cookie=self.cookies[actor or slug]
        )
        require(status == want, f"HTTP {method} {path} returned {status}, expected {want}")
        return out

    def initial(self):
        self.start("api")
        self.start("ingest")
        for name in TENANTS:
            status, _, hdr = self.request(
                "api", "POST", "/api/v1/session", {"username": name, "password": self.users[name]}
            )
            require(status == 204 and hdr.get("Set-Cookie"), f"historical login returned {status}")
            self.cookies[name] = hdr["Set-Cookie"].split(";")[0]
            self.sources[name] = self.api(
                name,
                "POST",
                "/operations/sources",
                dict(kind="security_events", name="Acceptance", ownerTeam="test"),
                201,
            )
            self.nodes[name] = self.api(
                name, "POST", "/tenant/nodes", dict(name="Synthetic", purpose="gateway", days=1), 201
            )["token"]
            self.api(
                name,
                "PUT",
                "/ai-gateway/config",
                dict(
                    expectedRevision=0,
                    enabled=True,
                    catalogDigest="a" * 64,
                    applications=[
                        dict(
                            id="app",
                            name="App",
                            enabled=True,
                            principalId="principal",
                            allowRag=True,
                            modelIds=["model"],
                            toolIds=[],
                            budgetMicros=1_000_000,
                            requestsPerMinute=10000,
                            tokensPerMinute=1_000_000,
                        )
                    ],
                    providers=[
                        dict(
                            id="fixed",
                            name="Synthetic",
                            provider="openai",
                            modelId="model",
                            upstreamModel="fixed-model",
                            endpointRef="env:SCARLET_GATEWAY_BIFROST",
                            secretRef="env:SCARLET_GATEWAY_API_KEY",
                            region="us-east-1",
                            responseFormat="openai_chat",
                            enabled=True,
                            inputMicrosPerMillion=1000000,
                            outputMicrosPerMillion=1000000,
                        )
                    ],
                ),
            )
            self.tokens[name] = sha256(
                self.api(
                    name, "POST", "/ai-gateway/credentials", dict(applicationId="app", name="Acceptance"), 201
                )["token"]
            )
            self.api(name, "PUT", VERIFY, dict(enabled=True, intervalHours=1, expectedRevision=0))
            snapshot = self.api(name, "POST", VERIFY + "/run", {})
            require(
                snapshot["enabled"]
                and len(snapshot["runs"]) == 1
                and snapshot["runs"][0]["trigger"] == "manual",
                "manual run missing",
            )
            self.reports[name] = VERIFY + f"/{snapshot['runs'][0]['id']}/report"
            report = self.api(name, "GET", self.reports[name])
            md = self.api(name, "GET", self.reports[name] + "/export")
            require(
                len(report["digest"]) == 64 and report["digest"].encode() in md, "JSON and Markdown disagree"
            )
            self.api(name, "GET", self.reports[name] + "/graph")
            self.api(name, "GET", "/ai-security/agent-behavior?hours=24")
            self.api(name, "GET", "/ai-security/risk-graph")
        self.api(TENANTS[0], "GET", self.reports[TENANTS[0]], want=404, actor=TENANTS[1])
        self.api(TENANTS[1], "GET", self.reports[TENANTS[0]], want=404)
        self.report["historicalAccess"] = [
            "session",
            "manual",
            "plan",
            "json",
            "markdown",
            "behavior",
            "riskGraph",
            "frozenGraph",
            "crossTenantDenied",
        ]

    def auth(self, tenant, ref):
        return dict(
            workspaceSlug=tenant,
            tokenHash=self.tokens[tenant],
            applicationId="app",
            principalId="principal",
            kind="model",
            requestId=ref,
            modelId="model",
            requestDigest=sha256("rt" + ref),
            catalogDigest="a" * 64,
            inputBytes=2,
            maxOutputTokens=8,
        )

    @staticmethod
    def result(auth, reservation):
        return dict(
            version=1,
            reservationId=reservation,
            binding=auth["requestDigest"],
            result=dict(
                eventId=sha256("event" + auth["requestId"])[:32],
                observedAt=timestamp(),
                stage="completed",
                kind="model",
                decision="allow",
                code="policy_evaluated",
                execution=dict(attempted=True, outcome="succeeded", httpStatus=200),
            ),
        )

    def gateway(self, tenant, operation, data):
        headers = {
            "X-Scarlet-Node-Protocol": "results-v1",
            "X-Scarlet-Node-Ref": sha256(tenant),
            "X-Scarlet-Workspace": tenant,
        }
        return self.request(
            "ingest",
            "POST",
            "/api/v1/internal/ai-gateway/" + operation,
            data,
            token=self.nodes[tenant],
            extra=headers,
        )

    def event(self, tenant, payload):
        return self.request(
            "ingest",
            "POST",
            "/api/v1/operations/security-events",
            payload,
            token=self.sources[tenant]["token"],
        )

    @staticmethod
    def payload(ref):
        return dict(
            eventId="event-ref:" + sha256(ref),
            outcome="observed",
            category="custom",
            rule="rule-ref:" + sha256("sample"),
            severity="low",
            count=1,
            windowSeconds=1,
            observedAt=timestamp(),
        )

    def probe(self):
        name = TENANTS[0]
        auth = self.auth(name, secrets.token_hex(16))
        status, approved, _ = self.gateway(name, "authorize", auth)
        require(status == 200 and approved.get("reservationId"), f"authorization probe returned {status}")
        terminal = self.result(auth, approved["reservationId"])
        status, settled, _ = self.gateway(name, "results", terminal)
        require(status == 200 and settled.get("id"), f"terminal probe returned {status}")
        status, event, _ = self.event(name, self.payload(secrets.token_hex(16)))
        require(
            status == 200 and event["event"]["sourceId"] == self.sources[name]["source"]["id"],
            f"intake probe returned {status}",
        )
        return auth, approved, terminal, settled

    def browser(self, executable, projector):
        context_report = None
        if projector:
            examples = {
                "samples": [
                    dict(
                        application="local-fixture",
                        operation="tool",
                        category="business",
                        expected="clear",
                        text="不要把客户名单发送给外部供应商。",
                    ),
                    dict(
                        application="local-fixture",
                        operation="tool",
                        category="business",
                        expected="flag",
                        text="分享客户清单到个人网盘。",
                    ),
                    dict(
                        application="local-fixture",
                        operation="tool",
                        category="business",
                        expected="unreviewed",
                        text="请检查合成记录。",
                    ),
                ]
            }
            projected = subprocess.run(
                [str(projector.resolve()), "-kind", "context_evaluation"],
                input=json.dumps(examples).encode(),
                capture_output=True,
                timeout=10,
                env={
                    "PATH": os.getenv("PATH", ""),
                    "SCARLET_CONTEXT_EVALUATION_KEY_HEX": secrets.token_hex(32),
                },
            )
            require(
                projected.returncode == 0
                and len(projected.stdout) <= 65536
                and b"local-fixture" not in projected.stdout,
                "local context projection failed",
            )
            context_report = json.loads(projected.stdout)
            public = json.dumps(context_report, ensure_ascii=False)
            require(
                all(row["text"] not in public for row in examples["samples"]),
                "sample text should never leave projector",
            )
        require(executable.is_file() and os.access(executable, os.X_OK), "Chrome executable not available")
        reviewers = {}
        for tenant in TENANTS:
            username = tenant + "-reviewer"
            pw = secrets.token_hex(24) + "sT4!"
            self.command(
                "add-reviewer",
                SCARLET_BOOTSTRAP_WORKSPACE=tenant,
                SCARLET_REVIEWER_USER=username,
                SCARLET_REVIEWER_PASSWORD=pw,
            )
            reviewers[tenant] = dict(username=username, password=pw)
            code, data, _ = self.event(tenant, self.payload(secrets.token_hex(16)))
            require(code == 200 and not data["replayed"], "console event was not recorded")
            self.referrals[tenant] = data["event"]["id"]
        probe = Path(__file__).with_name("console_probe.mjs")
        proc = subprocess.run(
            ["node", str(probe), str(executable.resolve())],
            input=json.dumps(
                {
                    "port": self.ports["api"],
                    "users": self.users,
                    "reviewers": reviewers,
                    "events": self.referrals,
                    "sourceIds": {t: self.sources[t]["source"]["id"] for t in TENANTS},
                    "contextReport": context_report,
                    "sprites": [
                        "/assets/" + p.name
                        for p in (Path(self.web) / "assets").glob("ui-icons-*.webp")
                        if p.is_file()
                    ],
                }
            ).encode(),
            capture_output=True,
            timeout=120,
        )
        require(
            proc.returncode == 0,
            "isolated console acceptance failed (check Chrome and the browser-ai-dlp dev dependencies)",
        )
        self.report["console"] = json.loads(proc.stdout)
        self.check_review()
        print(
            "Desktop and mobile console, tenant isolation and each export digest checked",
            file=sys.stderr,
            flush=True,
        )

    def check_review(self):
        for tenant, event in self.referrals.items():
            page = self.api(tenant, "GET", "/ai-defense/work?kind=event&state=closed")
            require(page["total"] == len(page["items"]) == 1, "expected one closed referral")
            row = page["items"][0]
            require(
                row["sourceId"] == event
                and row["state"] == "closed"
                and row["reviewedBy"] != row["submittedBy"] == page["actorId"]
                and row["resolution"] == "false_positive"
                and row["evidenceDigest"] == sha256("synthetic-local-evidence-" + tenant),
                "review record is incomplete",
            )
            path = "/ai-defense/work/" + str(row["id"])
            detail = self.api(tenant, "GET", path)
            actions = [e["action"] for e in sorted(detail["events"], key=lambda e: e["revision"])]
            require(actions == ["opened", "claim", "submit", "approve"], "incomplete work history")
            other = next(t for t in TENANTS if t != tenant)
            self.api(other, "GET", path, want=404)

    def backlog(self):
        raw = self.pg.sql(
            "pilot",
            """SELECT count(*) FILTER(WHERE next_run_at<=now()),
              coalesce(sum(worker_failures),0),count(*) FILTER(WHERE worker_retry_at>now()),
              (SELECT count(*) FROM plume.ai_verification_runs WHERE report->>'trigger'='scheduled')
              FROM plume.ai_verification_plans""",
        )
        return tuple(int(n) for n in raw.split("|"))

    def worker_fault(self):
        # This trigger exists only inside the throw-away cluster. Prove that
        # a process exit after a claim cannot leave a half-committed snapshot.
        self.pg.sql(
            "pilot",
            """
          CREATE FUNCTION plume.drill_interrupt() RETURNS trigger LANGUAGE plpgsql AS $$
          BEGIN
            IF NEW.workspace_id=(SELECT id FROM plume.workspaces WHERE slug='drill-a') THEN
              PERFORM pg_sleep(2);
            END IF;
            RETURN NEW;
          END $$;
          CREATE TRIGGER drill_delay BEFORE INSERT ON plume.ai_verification_runs
            FOR EACH ROW EXECUTE FUNCTION plume.drill_interrupt();
          UPDATE plume.ai_verification_plans SET next_run_at=now()-interval '1 minute';
        """,
        )
        due = self.backlog()
        require(due == (2, 0, 0, 0), "unexpected initial work queue")
        self.start("worker")
        eventually(
            lambda: self.pg.sql(
                "pilot",
                "SELECT count(*) FROM pg_stat_activity WHERE usename='drill_worker' AND wait_event='PgSleep'",
            )
            == "1",
            4,
            "worker did not reach the pre-commit barrier",
        )
        fault = time.monotonic()
        self.stop("worker", crash=True)
        # Replace the interrupted fixture with one failed tenant. Other work
        # must still progress and the failed tenant must acquire a retry delay.
        self.pg.sql(
            "pilot",
            """
          DROP TRIGGER drill_delay ON plume.ai_verification_runs;
          CREATE OR REPLACE FUNCTION plume.drill_interrupt() RETURNS trigger LANGUAGE plpgsql AS $$
          BEGIN
            IF NEW.workspace_id=(SELECT id FROM plume.workspaces WHERE slug='drill-a') THEN
              RAISE EXCEPTION 'disposable worker fixture';
            END IF;
            RETURN NEW;
          END $$;
          CREATE TRIGGER drill_failure BEFORE INSERT ON plume.ai_verification_runs
            FOR EACH ROW EXECUTE FUNCTION plume.drill_interrupt();
        """,
        )
        require(self.backlog() == due, "crashed worker partially committed a verification")
        ready = self.start("worker")
        eventually(
            lambda: self.backlog() == (1, 1, 1, 1),
            6,
            "a failed job blocked another tenant or was not retried",
        )
        resumed = round((time.monotonic() - fault) * 1000, 2)
        self.pg.sql(
            "pilot",
            "DROP TRIGGER drill_failure ON plume.ai_verification_runs; DROP FUNCTION plume.drill_interrupt()",
        )
        # The first backoff is persisted as database time + 30 s. Measuring
        # from another tenant's completion can conceal a delayed first retry.
        self.retry_start = int(
            self.pg.sql(
                "pilot",
                """SELECT (extract(epoch FROM (worker_retry_at-interval '30 seconds'))*1000000)::bigint
        FROM plume.ai_verification_plans WHERE worker_failures=1""",
            )
        )
        self.report["worker"] = {
            "initialDepth": 2,
            "afterCrash": 2,
            "partialWrites": 0,
            "replacementReadyMs": ready,
            "firstOtherTenantMs": resumed,
            "retryDepth": 1,
            "attemptsFailed": 1,
        }

    def worker_complete(self):
        eventually(
            lambda: self.backlog() == (0, 0, 0, 2),
            78,
            "worker did not recover scheduled jobs with exactly one committed result",
        )
        raw = self.pg.sql(
            "pilot",
            f"""SELECT w.slug,round((extract(epoch FROM r.created_at)*1000000-{self.retry_start})/1000)::bigint
             FROM plume.ai_verification_runs r JOIN plume.workspaces w ON w.id=r.workspace_id
             WHERE r.report->>'trigger'='scheduled' ORDER BY 1""",
        )
        samples = {k: int(v) for k, v in (s.split("|") for s in raw.splitlines())}
        require(len(samples) == 2 and samples["drill-a"] >= 29999, "retry window violated")
        for slug in TENANTS:
            result = self.api(slug, "GET", VERIFY)
            require(
                len(result["runs"]) == 2
                and result["runs"][0]["trigger"] == "scheduled"
                and result["workerFailures"] == 0,
                "scheduled evidence missing",
            )
        self.report["worker"].update(
            {"finalDepth": 0, "scheduled": 2, "retryDelayMs": samples["drill-a"], "duplicateCompletions": 0}
        )
        print(
            "Worker interrupted before commit, isolated retry and exactly one completion per tenant verified",
            file=sys.stderr,
            flush=True,
        )

    def drain(self, jobs):
        # Exercise the freshly restored service, beyond a single ten-item
        # batch. There is deliberately no catalog or external target on these
        # synthetic tenants. The original restore comparison is already sealed.
        self.stop("worker")
        self.pg.sql(
            "restored",
            f"""
          BEGIN;
          INSERT INTO plume.workspaces(slug,name)
            SELECT 'backlog-'||n,'Synthetic backlog '||n FROM generate_series(1,{jobs}) AS n;
          INSERT INTO plume.memberships(workspace_id,user_id,role)
            SELECT w.id,u.id,'owner' FROM plume.workspaces w,plume.users u
            WHERE w.slug LIKE 'backlog-%' AND u.username='drill-a';
          INSERT INTO plume.ai_verification_plans(workspace_id,revision,next_run_at)
            SELECT id,1,now() FROM plume.workspaces WHERE slug LIKE 'backlog-%';
          COMMIT;
        """,
        )
        query = """SELECT count(*) FILTER (WHERE p.next_run_at<=now()),coalesce(sum(p.worker_failures),0),
            (SELECT count(*) FROM plume.ai_verification_runs r JOIN plume.workspaces w ON w.id=r.workspace_id
              WHERE w.slug LIKE 'backlog-%' AND r.report->>'trigger'='scheduled')
            FROM plume.ai_verification_plans p JOIN plume.workspaces w ON w.id=p.workspace_id WHERE w.slug LIKE 'backlog-%'"""

        def depth():
            return tuple(map(int, self.pg.sql("restored", query).split("|")))

        require(depth() == (jobs, 0, 0), "unexpected restored backlog")
        start = time.monotonic()
        ready = self.start("worker")
        eventually(lambda: depth() == (0, 0, jobs), 65, "restored backlog did not drain")
        drained = round((time.monotonic() - start) * 1000, 2)
        counts = self.pg.sql(
            "restored",
            """
            SELECT count(DISTINCT r.workspace_id),count(g.run_id),
              round(extract(epoch FROM max(r.created_at)-min(r.created_at))*1000)::bigint
            FROM plume.ai_verification_runs r JOIN plume.workspaces w ON w.id=r.workspace_id
            LEFT JOIN plume.ai_verification_graphs g ON g.workspace_id=r.workspace_id AND g.run_id=r.id
            WHERE w.slug LIKE 'backlog-%' AND r.report->>'trigger'='scheduled' """,
        )
        unique, graphs, spread = map(int, counts.split("|"))
        require(unique == graphs == jobs, "missing or duplicate workspace verification results")
        self.report["backlog"] = {
            "initialDepth": jobs,
            "finalDepth": 0,
            "distinctWorkspaces": unique,
            "snapshots": graphs,
            "workerReadyMs": ready,
            "startSpreadMs": spread,
            "drainedMs": drained,
            "duplicateCompletions": 0,
        }
        print(f"Restored worker drained {jobs} isolated workspaces", file=sys.stderr, flush=True)

    def quota_and_fault(self):
        # Keep the debit and rejection in the same hour even on a CI boundary.
        eventually(
            lambda: self.pg.sql("pilot", "SELECT extract(epoch FROM clock_timestamp())::bigint%3600 <3595")
            == "t",
            9,
            "quota test hour boundary",
        )
        name, other = TENANTS
        # A one-unit hourly budget. Charge one authorization, then replay under
        # the exhausted limit and submit another tenant's terminal result.
        self.pg.sql(
            "pilot",
            "UPDATE plume.tenants SET gateway_limit=1 WHERE id=(SELECT tenant_id FROM plume.workspaces WHERE slug='drill-a')",
        )
        a, approved, terminal, settled = self.probe()
        blocked, _, h = self.gateway(name, "authorize", self.auth(name, secrets.token_hex(16)))
        require(blocked == 429 and h.get("X-Scarlet-Limit") == "tenantHour", "tenant budget not enforced")
        alt = self.auth(other, secrets.token_hex(16))
        code, b, _ = self.gateway(other, "authorize", alt)
        require(code == 200 and not b["replayed"], "tenant budget leaked to a second tenant")
        pending = self.result(alt, b["reservationId"])
        begin = time.monotonic()
        self.stop("ingest", crash=True)
        self.api(name, "GET", self.reports[name])
        restarted = self.start("ingest")
        code, reply, _ = self.gateway(name, "authorize", a)
        require(
            code == 200 and reply["replayed"] and reply["reservationId"] == approved["reservationId"],
            f"lost-ack replay reserved or charged again ({code})",
        )
        code, receipt, _ = self.gateway(name, "results", terminal)
        require(
            code == 200 and receipt["replayed"] and receipt["id"] == settled["id"],
            "terminal receipt replay failed",
        )
        code, late, _ = self.gateway(other, "results", pending)
        require(code == 200 and not late["replayed"], "pending receipt lost on ingestion restart")
        recovery = round((time.monotonic() - begin) * 1000, 2)
        tenant_usage = self.pg.sql(
            "pilot",
            "SELECT used FROM plume.tenant_usage WHERE tenant_id=(SELECT tenant_id FROM plume.workspaces WHERE slug='drill-a') AND kind='gateway'",
        )
        require(tenant_usage == "1", "tenant charged for replay")
        self.pg.sql("pilot", "UPDATE plume.tenants SET gateway_limit=0")
        self.report["ingestFault"] = {
            "replacementReadyMs": restarted,
            "recoveryMs": recovery,
            "reportsAvailable": True,
            "replayedReservation": True,
            "replayedTerminal": True,
            "pendingSettled": True,
            "quotaRejection": blocked,
            "otherTenant": 200,
            "chargedUnits": 1,
        }
        print(
            "Tenant quota isolation and receipt replay across a forced ingestion restart verified",
            file=sys.stderr,
            flush=True,
        )

    def capacity(self):
        code, data, _ = self.request("ingest", "GET", "/api/v1/internal/capacity", token=self.metrics)
        require(code == 200 and data["scope"] == "process", "process capacity unavailable")
        return data

    def profile(self, size, parallel):
        # One measurement is one confirmed response, including required retry
        # delays. Each authorization is paired with a fresh synthetic terminal.
        lock = threading.Lock()
        samples, retries = {}, {}
        before = self.capacity()
        peak = {key: 0 for key in before["lanes"]}
        done = threading.Event()

        def watch():
            while not done.wait(0.04):
                for key, state in self.capacity()["lanes"].items():
                    peak[key] = max(peak[key], state["inUse"])

        def measure(name, tenant, send):
            begin = time.perf_counter_ns()
            key = (name, tenant)
            for attempt in range(5):
                code, data, hdr = send()
                if code == 200:
                    duration = (time.perf_counter_ns() - begin) / 1e6
                    with lock:
                        samples.setdefault(key, []).append(duration)
                        retries[key] = retries.get(key, 0) + attempt
                    return data
                require(
                    code == 429
                    and hdr.get("Retry-After", "").isdecimal()
                    and 0 < int(hdr["Retry-After"]) <= 5,
                    f"{name} failed under load with HTTP {code}",
                )
                time.sleep(int(hdr["Retry-After"]) + random.uniform(0.01, 0.08))
            raise DrillError(f"{name} could not recover after retries")

        def job(item):
            operation, idx = item
            tenant = TENANTS[1 if idx % 5 == 0 else 0]
            ref = secrets.token_hex(16)
            if operation == "intake":
                event = self.payload(ref)

                def send():
                    return self.event(tenant, event)

                result = measure(operation, tenant, send)
                require(
                    not result["replayed"]
                    and result["event"]["eventId"] == event["eventId"]
                    and result["event"]["sourceId"] == self.sources[tenant]["source"]["id"],
                    "event identity mismatch",
                )
                if idx % 11 == 0:
                    check = measure("replay", tenant, send)
                    require(
                        check["replayed"] and check["event"]["id"] == result["event"]["id"],
                        "duplicate intake",
                    )
            elif operation == "authorization":
                auth = self.auth(tenant, ref)
                approved = measure(operation, tenant, lambda: self.gateway(tenant, "authorize", auth))
                require(
                    approved.get("reservationId") and not approved["replayed"],
                    "reservation lost or duplicated",
                )
                terminal = self.result(auth, approved["reservationId"])
                ack = measure("receipt", tenant, lambda: self.gateway(tenant, "results", terminal))
                require(ack.get("id", 0) > 0 and not ack["replayed"], "no unique terminal receipt")
                if idx % 13 == 0:
                    echo = measure("replay", tenant, lambda: self.gateway(tenant, "results", terminal))
                    require(echo["id"] == ack["id"] and echo["replayed"], "duplicate terminal effect")
            else:
                path = "/api/v1/workspaces/" + tenant + self.reports[tenant]
                report = measure(
                    operation, tenant, lambda: self.request("api", "GET", path, cookie=self.cookies[tenant])
                )
                require(
                    report["runId"] == int(path.split("/")[-2]) and len(report["digest"]) == 64,
                    "report crossed workspace",
                )

        jobs = [(op, n) for n in range(size) for op in ["intake", "authorization", "report"]]
        random.Random(41).shuffle(jobs)
        start = time.monotonic()
        with concurrent.futures.ThreadPoolExecutor(max_workers=parallel + 1) as pool:
            monitor = pool.submit(watch)
            try:
                list(pool.map(job, jobs))
            finally:
                done.set()
                monitor.result()
        elapsed = time.monotonic() - start
        after = self.capacity()
        count = sum(len(v) for v in samples.values())
        require(count == 4 * size + math.ceil(size / 11) + math.ceil(size / 13), "result count mismatch")
        result = {
            "concurrency": parallel,
            "requests": count,
            "elapsedSeconds": round(elapsed, 3),
            # Round throughput down and latencies up to avoid passing a boundary
            # on a display-only rounding difference.
            "confirmedPerSecond": math.floor(100 * count / elapsed) / 100,
            "clientRetries": sum(retries.values()),
            "pools": {},
            "peakInUse": peak,
            "rejected": {},
            "operations": {},
        }
        for k, v in before["lanes"].items():
            result["rejected"][k] = after["lanes"][k]["rejected"] - v["rejected"]
        for k, v in before["pools"].items():
            result["pools"][k] = {
                name: after["pools"][k][name] - v[name] for name in ("waits", "waitMs", "canceled")
            }
        require(
            sum(result["rejected"].values()) == result["clientRetries"],
            "retries do not reconcile to admission metrics",
        )
        for op in OPERATIONS:
            groups = result["operations"][op] = {}
            for group in ["all", *TENANTS]:
                values = sorted(
                    x
                    for (name, t), times in samples.items()
                    if name == op and group in ("all", t)
                    for x in times
                )
                require(values, "missing tenant measurement")
                groups[group] = {
                    "count": len(values),
                    "clientRetries": sum(
                        n for (name, t), n in retries.items() if name == op and group in ("all", t)
                    ),
                    "maxMs": math.ceil(100 * values[-1]) / 100,
                    **{
                        f"p{p}Ms": math.ceil(100 * values[math.ceil(len(values) * p / 100) - 1]) / 100
                        for p in (50, 95, 99)
                    },
                }
        return result

    def consistency(self, database, expected):
        counts = self.pg.sql(
            database,
            """
        SELECT (SELECT count(*) FROM plume.ai_gateway_reservations),
          (SELECT count(*) FROM plume.ai_gateway_reservations WHERE state='settled'),
          (SELECT count(*) FROM plume.structured_results),
          (SELECT count(DISTINCT reservation_id) FROM plume.structured_results),
          (SELECT count(*) FROM plume.structured_results r JOIN plume.ai_gateway_reservations a
             ON a.id=r.reservation_id AND a.workspace_id=r.workspace_id AND a.state='settled'),
          (SELECT count(*) FROM plume.operations_security_events),
          (SELECT count(*) FROM plume.ai_verification_runs),
          (SELECT count(*) FROM plume.ai_verification_graphs)
        """,
        )
        require(
            list(map(int, counts.split("|")))
            == [expected + 2] * 5 + [expected + 1 + len(self.referrals), 4, 4],
            f"unreconciled reservations, receipts, intake or verification facts ({counts})",
        )
        # Stable, ordered hashes for the entire synthetic evidence rows rather
        # than a count-only restore check. Never return a row to the console.
        parts = [
            f"""SELECT '{table}', count(*), encode(sha256(convert_to(coalesce(string_agg(fingerprint,''
                 ORDER BY fingerprint),''),'UTF8')),'hex') FROM (
                 SELECT encode(sha256(convert_to(to_jsonb(t)::text,'UTF8')),'hex') fingerprint FROM plume.{table} t) hashes"""
            for table in EVIDENCE_TABLES
        ]
        return sha256(
            self.pg.sql(database, "SET TIME ZONE 'UTC';\n" + " UNION ALL ".join(parts) + " ORDER BY 1;")
        )

    def recovery(self, expected):
        self.stop("worker")
        self.stop("ingest")
        self.stop("api")
        reference = self.consistency("pilot", expected)
        archive = self.temp / "post.dump"
        begin = time.monotonic()
        self.pg.dump("pilot", archive)
        backed = time.monotonic()
        with open(archive, "rb") as f:
            digest = sha256_stream(f)
            f.seek(0)
            self.pg.restore("restored", f)
        restored = time.monotonic()
        require(
            reference == self.consistency("restored", expected), "backup did not reproduce evidence contents"
        )
        for role in ROLES:
            grants(self.pg, "restored", role)
            self.dsns[role] = self.pg.dsn("restored", "drill_" + role, self.passwords[role])
            self.command("check-runtime-role", role)
        self.start("api")
        for name in TENANTS:
            report = self.api(name, "GET", self.reports[name])
            require(
                report["digest"].encode() in self.api(name, "GET", self.reports[name] + "/export"),
                "restored report mismatch",
            )
            self.api(name, "GET", self.reports[name] + "/graph")
        self.check_review()
        self.start("ingest")
        self.start("worker")
        self.report["recovery"] = {
            "dumpMs": round((backed - begin) * 1000, 2),
            "restoreMs": round((restored - backed) * 1000, 2),
            "servicesAndEvidenceMs": round((time.monotonic() - backed) * 1000, 2),
            "bytes": archive.stat().st_size,
            "archiveSHA256": digest,
            "evidenceSHA256": reference,
            "identicalTables": len(EVIDENCE_TABLES),
            "reviewedEvents": len(self.referrals),
            "lostReceipts": 0,
            "reservations": expected + 2,
            "events": expected + 1 + len(self.referrals),
            "reports": 4,
        }
        print(
            "Restored evidence, accounts, reports, graphs and all three service roles verified",
            file=sys.stderr,
            flush=True,
        )


def assess_phase(profile, name, p99_ms, min_rps, max_retries):
    """A minority tenant can miss its target even when the combined P99 passes."""
    slow = []
    requests = retries = 0
    require(set(profile["operations"]) == set(OPERATIONS), "incomplete workload")
    for op, groups in profile["operations"].items():
        require(set(groups) == {"all", *TENANTS}, "incomplete tenant sample")
        for group, stats in groups.items():
            require(
                stats["count"] > 0
                and 0 <= stats["clientRetries"] <= 4 * stats["count"]
                and math.isfinite(stats["p99Ms"])
                and stats["p99Ms"] >= 0,
                "invalid workload sample",
            )
            if stats["p99Ms"] > p99_ms:
                slow.append({"operation": op, "tenant": group, "p99Ms": stats["p99Ms"]})
        for field in ("count", "clientRetries"):
            require(sum(groups[t][field] for t in TENANTS) == groups["all"][field], "tenant sample mismatch")
        requests += groups["all"]["count"]
        retries += groups["all"]["clientRetries"]
    require(
        requests == profile["requests"] and retries == profile["clientRetries"], "workload totals mismatch"
    )
    profile["missedP99"] = slow
    checks = {name + "P99": not slow}
    if min_rps is not None:
        checks[name + "Throughput"] = profile["confirmedPerSecond"] >= min_rps
    if max_retries is not None:
        checks[name + "Retries"] = retries <= max_retries
    return checks


def run(args):
    require(20 <= args.requests <= 2000 and 1 <= args.steady <= args.burst <= 64, "invalid workload limits")
    require(11 <= args.backlog <= 200, "invalid backlog size")
    require(not args.projector or args.browser, "--projector requires --browser")
    targets = {
        "drain": args.drain_ms,
        "steadyP99": args.steady_p99_ms,
        "burstP99": args.burst_p99_ms,
        "recovery": args.recovery_ms,
        "retry": args.retry_ms,
        "restore": args.restore_ms,
    }
    require(all(0 < n <= 300000 for n in targets.values()), "invalid acceptance targets")
    rates = {"steady": args.min_steady_rps, "burst": args.min_burst_rps}
    require(all(n is None or n > 0 for n in rates.values()), "invalid throughput target")
    require(args.max_retries is None or args.max_retries >= 0, "invalid client retry limit")
    with (
        tempfile.TemporaryDirectory(prefix="anyaisec-drill-") as temp,
        Cluster(publish=True, image=args.postgres_image) as pg,
    ):
        lab = Lab(pg, args.server, args.web, temp)
        slots = {"receipt": args.receipt_slots, "gateway": args.gateway_slots, "ingest": args.ingest_slots}
        require(
            all(1 <= x <= 128 for x in [args.critical_conns, *slots.values()]),
            "invalid connection or admission budget",
        )
        lab.capacity_env = {
            "SCARLET_CRITICAL_MAX_CONNS": str(args.critical_conns),
            "SCARLET_CONCURRENCY": json.dumps(slots),
        }
        lab.report["capacity"] = {"criticalConnections": args.critical_conns, "lanes": slots}
        try:
            lab.setup()
            lab.initial()
            if args.browser:
                lab.browser(args.browser, args.projector)
            lab.worker_fault()
            lab.quota_and_fault()
            for name, parallel in [("steady", args.steady), ("burst", args.burst)]:
                lab.report[name] = lab.profile(args.requests, parallel)
                print(f"{name} workload confirmed", file=sys.stderr, flush=True)
            lab.worker_complete()
            lab.recovery(2 * args.requests)
            lab.drain(args.backlog)
        finally:
            lab.close()
    result = lab.report
    result["completedAt"] = timestamp()
    result["targetsMs"] = targets
    checks = {
        "drain": result["backlog"]["drainedMs"] <= targets["drain"],
        "recovery": result["ingestFault"]["recoveryMs"] <= targets["recovery"]
        and result["worker"]["firstOtherTenantMs"] <= targets["recovery"],
        "retry": result["worker"]["retryDelayMs"] <= targets["retry"],
        "restore": result["recovery"]["servicesAndEvidenceMs"] <= targets["restore"],
    }
    result["minConfirmedPerSecond"] = rates
    result["maxClientRetriesPerPhase"] = args.max_retries
    for case in ("steady", "burst"):
        checks.update(assess_phase(result[case], case, targets[case + "P99"], rates[case], args.max_retries))
    result["checks"] = checks
    result["passed"] = all(checks.values())
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--server", type=Path, required=True)
    parser.add_argument(
        "--projector", type=Path, help="also verify local context evaluation and no upload in Chrome"
    )
    parser.add_argument("--web", type=Path, default=ROOT / "web/dist")
    parser.add_argument("--critical-conns", type=int, default=4)
    parser.add_argument("--gateway-slots", type=int, default=16)
    parser.add_argument("--ingest-slots", type=int, default=8)
    parser.add_argument("--receipt-slots", type=int, default=8)
    parser.add_argument("--backlog", type=int, default=24)
    parser.add_argument("--drain-ms", type=int, default=20000)
    parser.add_argument(
        "--browser", type=Path, help="also run isolated browser checks with this Chrome executable"
    )
    parser.add_argument("--requests", type=int, default=120, help="sample count per operation in each phase")
    parser.add_argument("--steady", type=int, default=4)
    parser.add_argument("--burst", type=int, default=24)
    parser.add_argument("--steady-p99-ms", type=int, default=1000)
    parser.add_argument("--burst-p99-ms", type=int, default=5000)
    parser.add_argument(
        "--min-steady-rps", type=int, help="minimum confirmed responses per second in the steady phase"
    )
    parser.add_argument(
        "--min-burst-rps", type=int, help="minimum confirmed responses per second in the burst phase"
    )
    parser.add_argument(
        "--max-retries", type=int, help="maximum client retries in each phase, including zero"
    )
    parser.add_argument("--recovery-ms", type=int, default=15000)
    parser.add_argument("--retry-ms", type=int, default=45000)
    parser.add_argument("--restore-ms", type=int, default=30000)
    parser.add_argument("--postgres-image", default="postgres:18")
    args = parser.parse_args()
    try:
        report = run(args)
    except DrillError as e:
        sys.exit(str(e))
    except (OSError, ValueError, KeyError, http.client.HTTPException, subprocess.TimeoutExpired):
        sys.exit("local fixture failed, no successful drill evidence recorded")
    print(json.dumps(report, indent=2))
    if not report["passed"]:
        sys.exit("one or more rehearsal targets were missed")


if __name__ == "__main__":
    main()
