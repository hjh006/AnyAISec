"""PostgreSQL drill helpers. Never connect to, modify or clean an existing cluster."""

import hashlib
import os
import re
import secrets
import subprocess
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
MIGRATIONS = ROOT / "backend/internal/store/migrations"


class DrillError(Exception):
    """An operator-safe failure with no database or customer input in its message."""


def require(condition, message):
    if not condition:
        raise DrillError(message)


def sha256_stream(stream):
    h = hashlib.sha256()
    for block in iter(lambda: stream.read(1 << 20), b""):
        h.update(block)
    return h.hexdigest()


def migration_files():
    files = sorted(MIGRATIONS.glob("*.sql"))
    require(
        files and all(re.fullmatch(r"[0-9]{3}_[a-z0-9_]+\.sql", p.name) for p in files),
        "invalid or missing release migration sources",
    )
    return files


def migration_digest():
    """Match the service and web build digests (names and content)."""
    h = hashlib.sha256()
    for path in migration_files():
        h.update(path.name.encode("ascii") + b"\x00")
        h.update(hashlib.sha256(path.read_bytes()).digest())
    return h.hexdigest()


def validated_facts(raw):
    # Only aggregates and a digest computed inside the archive's container
    # cross the boundary. Never echo unknown names from a damaged ledger.
    parts = raw.split("|")
    require(
        len(parts) == 5
        and all(re.fullmatch("[0-9]{1,18}", part) for part in parts[:4])
        and re.fullmatch(r"[a-f0-9]{64}", parts[4]),
        "restored application schema is incomplete",
    )
    workspaces, memberships, owners, count = map(int, parts[:4])
    require(workspaces == owners and memberships >= workspaces, "restored workspace lacks an owner")
    files = migration_files()
    require(0 < count <= len(files), "restored migration count outside release history")
    names = "\n".join(p.name for p in files[:count])
    require(
        hashlib.sha256(names.encode("ascii")).hexdigest() == parts[4],
        "restored migration ledger is not a prefix of this release",
    )
    return dict(
        workspaces=workspaces,
        memberships=memberships,
        workspacesWithOwner=owners,
        migrations=count,
        latest=files[count - 1].name,
        ledgerSHA256=parts[4],
    )


def grants(pg, database, role, legacy=False):
    template = (ROOT / "docs/saas-runtime-grants.sql").read_text()
    if legacy:
        # Reproduce the grants available before the new relations existed.
        pre, block = template.split("-- BEGIN scoped service resources")
        _, post = block.split("-- END scoped service resources")
        template = pre + post
    pg.sql(
        database,
        template,
        "-v",
        f"service_role={role}",
        "-v",
        f"runtime_role=drill_{role}",
        what=f"grant {role} runtime access",
    )


class Cluster:
    """A throw-away instance with an anonymous PostgreSQL volume and no host mounts."""

    def __init__(self, *, publish=False, image="postgres:18"):
        require(
            re.fullmatch(r"postgres:18(?:\.[0-9]+-bookworm)?(?:@sha256:[0-9a-f]{64})?", image),
            "use an approved PostgreSQL 18 image",
        )
        self.image = image
        self.publish = publish
        self.password = secrets.token_hex(32)
        self.cid = None

    @staticmethod
    def docker(*args, stdin=None, data=None, stdout=subprocess.PIPE, env=None, timeout=120, what="docker"):
        try:
            out = subprocess.run(
                ["docker", *args],
                input=data,
                stdin=stdin,
                stdout=stdout,
                stderr=subprocess.PIPE,
                env=env,
                timeout=timeout,
                check=False,
            )
        except (OSError, subprocess.TimeoutExpired):
            raise DrillError(f"{what} unavailable or timed out") from None
        require(out.returncode == 0, f"{what} failed")
        return out.stdout

    def __enter__(self):
        env = dict(os.environ, POSTGRES_PASSWORD=self.password)
        network = ["--publish", "127.0.0.1::5432"] if self.publish else ["--network", "none"]
        # Never implicitly pull an image during a release check.
        cid = self.docker(
            "run",
            "--pull=never",
            "--detach",
            "--rm",
            "--label",
            "anyaisec.role=release-drill",
            "--env",
            "POSTGRES_PASSWORD",
            *network,
            self.image,
            env=env,
            what="temporary PostgreSQL startup",
        )
        self.cid = cid.decode().strip()
        require(re.fullmatch(r"[a-f0-9]{64}", self.cid), "unexpected container identity")
        try:
            deadline = time.monotonic() + 55
            while True:
                try:
                    self.docker(
                        "exec", self.cid, "pg_isready", "-h", "127.0.0.1", "-U", "postgres", timeout=6
                    )
                    break
                except DrillError:
                    require(time.monotonic() < deadline, "temporary PostgreSQL never became ready")
                    time.sleep(0.2)
            if self.publish:
                addr = self.docker("port", self.cid, "5432/tcp").decode().strip()
                require(
                    re.fullmatch(r"127\.0\.0\.1:[1-9][0-9]{0,4}", addr),
                    "temporary PostgreSQL must use loopback",
                )
                self.address = addr
            return self
        except BaseException:
            self.close()
            raise

    def close(self):
        if self.cid:
            self.docker("rm", "-f", "-v", self.cid, what="temporary PostgreSQL cleanup")
            self.cid = None

    def __exit__(self, *_):
        self.close()

    def run(self, *args, **kwargs):
        require(self.cid, "missing disposable cluster")
        return self.docker("exec", "-i", self.cid, *args, **kwargs)

    def create(self, database):
        self.run("createdb", "-U", "postgres", "-T", "template0", database, what="create drill database")

    def sql(self, database, statement, *options, what="database probe"):
        result = self.run(
            "psql",
            "-X",
            "-qAt",
            "-v",
            "ON_ERROR_STOP=1",
            "-U",
            "postgres",
            "-d",
            database,
            *options,
            data=statement.encode(),
            what=what,
        )
        return result.decode().strip()

    def dsn(self, database, user="postgres", password=None):
        require(self.publish, "isolated archive probes have no external address")
        return f"postgresql://{user}:{password or self.password}@{self.address}/{database}?sslmode=disable"

    def dump(self, database, path):
        with open(path, "xb") as out:
            os.fchmod(out.fileno(), 0o600)
            self.run("pg_dump", "-Fc", "-U", "postgres", "-d", database, stdout=out, what="backup")
            out.flush()
            os.fsync(out.fileno())

    def restore(self, database, stream, timeout=600):
        self.create(database)
        self.run(
            "pg_restore",
            "--exit-on-error",
            "--no-owner",
            "--no-privileges",
            "--single-transaction",
            "-U",
            "postgres",
            "-d",
            database,
            stdin=stream,
            timeout=timeout,
            what="isolated backup restoration",
        )

    def population(self, database, nonce):
        require(re.fullmatch("[a-f0-9]{64}", nonce), "invalid release probe nonce")
        query = (MIGRATIONS.parent / "release_population.sql").read_text(encoding="utf-8")
        require(query.count("$1") == 1, "unexpected roster query")
        value = self.sql(
            database,
            "SET default_transaction_read_only=on;\n" + query.replace("$1", "'" + nonce + "'") + ";",
            what="verify restored workspace membership",
        )
        require(re.fullmatch("[a-f0-9]{64}", value), "invalid restored population fingerprint")
        return value

    def facts(self, database):
        raw = self.sql(
            database,
            r"""
        SET default_transaction_read_only=on;
        SELECT (SELECT count(*) FROM plume.workspaces), (SELECT count(*) FROM plume.memberships),
          (SELECT count(*) FROM plume.workspaces w WHERE EXISTS (
              SELECT 1 FROM plume.memberships m JOIN plume.users u ON u.id=m.user_id
              WHERE m.workspace_id=w.id AND m.role='owner')),
          count(*),
          encode(sha256(convert_to(string_agg(version, E'\n' ORDER BY version COLLATE "C"), 'UTF8')), 'hex')
        FROM plume.schema_migrations;
        """,
            what="read restored workspaces, memberships and migration ledger",
        )
        return validated_facts(raw)
