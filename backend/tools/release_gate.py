"""Read-only service checks plus a real, network-isolated restore of a trusted custom-format backup."""

import argparse
import json
import os
from pathlib import Path
import re
import secrets
import stat
import subprocess
import sys
import time

from drill_cluster import Cluster, DrillError, migration_digest, migration_files, require, sha256_stream


def check_binary(path, expected):
    require(isinstance(expected, str) and re.fullmatch("[0-9a-f]{64}", expected), "invalid executable pin")
    try:
        with open(path, "rb") as handle:
            require(
                stat.S_ISREG(os.fstat(handle.fileno()).st_mode) and sha256_stream(handle) == expected,
                "executable differs from approved release",
            )
    except OSError:
        raise DrillError("cannot verify release executable") from None


def service(binary, role, *, web=None, dsn=None, loopback=False, key=None, bundle=None, nonce=None):
    # Pass only the one required role secret, never another role's credentials.
    env = {
        k: os.environ[k] for k in ("LANG", "HOME", "PATH", "SSL_CERT_FILE", "SSL_CERT_DIR") if k in os.environ
    }
    mode = "check-runtime-role" if dsn else "release-info"
    if nonce is not None:
        require(dsn and re.fullmatch("[0-9a-f]{64}", nonce), "invalid service comparison")
        env["SCARLET_RELEASE_NONCE"] = nonce
        mode = "check-release-database"
    path = Path(binary).resolve()
    # Verify an approved digest before starting a process, especially one
    # that receives a runtime credential. Still require trusted storage.
    if key is not None:
        check_binary(path, key)
    args = [str(path), "-mode", mode]
    env["SCARLET_SERVICE_ROLE"] = role
    if dsn:
        env["SCARLET_DB_DSN"] = dsn
    if key:
        env["SCARLET_SERVER_SHA256"] = key
    if bundle:
        env["SCARLET_WEB_SHA256"] = bundle
    if web:
        args.extend(["-web", str(web)])
    if loopback:
        args.append("-allow-insecure-loopback")
    try:
        result = subprocess.run(args, env=env, stdin=subprocess.DEVNULL, capture_output=True, timeout=60)
    except (OSError, subprocess.TimeoutExpired):
        raise DrillError(f"{role} executable unavailable or check timed out") from None
    if result.returncode:
        message = result.stderr.decode(errors="replace")
        # Runtime errors only list server-owned object names and privileges.
        missing = re.findall(
            r"plume\.[a-z0-9_]+(?:\.[a-z0-9_]+(?: sequence)?)? (?:SELECT|INSERT|UPDATE|DELETE|USAGE)", message
        )
        if missing:
            raise DrillError(f"{role} lacks " + ", ".join(missing))
        for reason in (
            "runtime role requires a writable primary",
            "release migration ledger differs from executable",
        ):
            if reason in message:
                raise DrillError(f"{role}: {reason}")
        what = (
            "migration or runtime permissions"
            if dsn
            else "release manifest, executable pin or console assets"
        )
        raise DrillError(f"{role} failed {what} check")
    if nonce is not None:
        try:
            observed = json.loads(result.stdout)
        except ValueError:
            raise DrillError(f"{role} returned an invalid database comparison") from None
        require(
            isinstance(observed, dict)
            and set(observed) == {"target", "population"}
            and all(isinstance(s, str) and re.fullmatch("[a-f0-9]{64}", s) for s in observed.values()),
            f"{role} returned an invalid database comparison",
        )
        return observed
    if not dsn:
        try:
            info = json.loads(result.stdout)
        except ValueError:
            raise DrillError(f"{role} returned invalid release information") from None
        require(
            isinstance(info, dict)
            and set(info)
            == {"format", "executable", "schema", "latest", "migrations"} | ({"web"} if web else set())
            and type(info.get("format")) is int
            and info["format"] == 1
            and type(info.get("migrations")) is int
            and info["migrations"] > 0
            and isinstance(info.get("latest"), str)
            and re.fullmatch("[0-9]{3}_[a-z0-9_]+[.]sql", info["latest"])
            and all(
                isinstance(info.get(k), str) and re.fullmatch("[a-f0-9]{64}", info[k])
                for k in ["schema", "executable"] + (["web"] if web else [])
            ),
            "missing release fingerprints",
        )
        check_binary(path, info["executable"])
        return info


def restore_probe(
    backup, digest, max_age_hours, expected_workspaces, timeout, image, expected_latest=None, *, roster=None
):
    require(0 < max_age_hours <= 720 and 0 < timeout <= 86400, "invalid backup age or restore target")
    require(expected_workspaces >= 0, "expected workspace count is required")
    require(re.fullmatch("[0-9a-f]{64}", digest), "a trusted backup SHA-256 is required")
    with open(backup, "rb") as inp:
        st = os.fstat(inp.fileno())
        require(
            stat.S_ISREG(st.st_mode) and st.st_size > 5 and inp.read(5) == b"PGDMP",
            "use a pg_dump custom archive",
        )
        require(
            0 <= time.time() - st.st_mtime <= max_age_hours * 3600,
            "backup file timestamp outside accepted window",
        )
        inp.seek(0)
        require(sha256_stream(inp) == digest, "backup digest mismatch")
        inp.seek(0)
        with Cluster(image=image) as pg:
            begin = time.monotonic()
            pg.restore("gate", inp, timeout)
            facts = pg.facts("gate")
            if expected_latest:
                require(
                    facts["latest"] == expected_latest,
                    "restored release differs from expected backup version",
                )
            if roster is not None:
                nonce, population = roster
                require(
                    secrets.compare_digest(pg.population("gate", nonce), population),
                    "workspace identities or membership roles changed since the backup",
                )
            duration = time.monotonic() - begin
            require(duration <= timeout, "restore target exceeded")
            require(
                facts["workspaces"] == expected_workspaces and facts["memberships"] >= expected_workspaces,
                "restored workspace or membership count inconsistent with expected population",
            )
        inp.seek(0)
        require(sha256_stream(inp) == digest, "backup changed during restore")
    return {**facts, "archiveSHA256": digest, "bytes": st.st_size, "restoreSeconds": round(duration, 3)}


def check(
    binaries,
    dsns,
    web,
    backup,
    digest,
    expected,
    *,
    loopback=False,
    image="postgres:18",
    max_age_hours=24,
    timeout=600,
    key=None,
    bundle=None,
    expected_latest=None,
):
    require(
        set(binaries) in ({"api", "worker"}, {"api", "ingest", "worker"}), "API and worker binaries required"
    )
    files = migration_files()
    info = None
    nonce, primary = secrets.token_hex(32), None
    for role in ("api", "worker", "ingest"):
        if role not in binaries:
            continue
        binary = binaries[role]
        require(dsns.get(role), f"missing {role} service DSN")
        current = service(
            binary,
            role,
            web=web if role == "api" else None,
            key=key if info is None else info["executable"],
            bundle=bundle,
        )
        if info is not None:
            require(
                all(current.get(k) == info[k] for k in ("executable", "schema", "latest", "migrations")),
                f"{role} and API are different builds",
            )
        else:
            require(
                current.get("schema") == migration_digest()
                and current.get("migrations") == len(files)
                and current.get("latest") == files[-1].name,
                "release checker and server require identical migration sources",
            )
            info = current
        observed = service(
            binary, role, dsn=dsns[role], loopback=loopback, nonce=nonce, key=current["executable"]
        )
        if primary is None:
            primary = observed
        else:
            require(
                observed["target"] == primary["target"],
                f"{role} and API did not reach the same database primary",
            )
            require(
                observed["population"] == primary["population"],
                f"{role} and API have different workspace membership views",
            )
    proof = restore_probe(
        backup,
        digest,
        max_age_hours,
        expected,
        timeout,
        image,
        expected_latest,
        roster=(nonce, primary["population"]),
    )
    require(
        proof["migrations"] <= info["migrations"] and proof["latest"] <= info["latest"],
        "archive requires a later release",
    )
    return {
        "release": info,
        "roles": list(binaries),
        "restored": proof,
        "samePrimary": True,
        "membershipPreserved": True,
        "pins": {"SCARLET_SERVER_SHA256": info["executable"], "SCARLET_WEB_SHA256": info["web"]},
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--restore-only",
        action="store_true",
        help="pre-upgrade archive rehearsal without service binaries or runtime DSNs",
    )
    parser.add_argument("--expected-latest", help="exact last migration filename expected in the backup")
    for name in ("api", "worker", "ingest", "web", "backup"):
        parser.add_argument("--" + name, required=name == "backup", type=Path)
    parser.add_argument("--backup-sha256", required=True)
    parser.add_argument("--expected-workspaces", required=True, type=int)
    parser.add_argument("--max-backup-age-hours", type=int, default=24)
    parser.add_argument("--restore-limit-seconds", type=int, default=600)
    parser.add_argument("--postgres-image", default="postgres:18")
    parser.add_argument("--allow-insecure-loopback", action="store_true")
    args = parser.parse_args()
    binaries = {k: v for k, v in vars(args).items() if k in ("api", "worker", "ingest") and v}
    dsns = {k: os.getenv("SCARLET_GATE_" + k.upper() + "_DSN") for k in binaries}
    try:
        if args.restore_only:
            if binaries or args.web:
                parser.error(
                    "--restore-only does not check services; omit --api, --worker, --ingest and --web"
                )
            proof = restore_probe(
                args.backup,
                args.backup_sha256,
                args.max_backup_age_hours,
                args.expected_workspaces,
                args.restore_limit_seconds,
                args.postgres_image,
                args.expected_latest,
            )
            print(json.dumps({"mode": "restore-only", "restored": proof}, indent=2))
            return
        if not (args.api and args.worker and args.web):
            parser.error("--api, --worker and --web are required for a release check")
        report = check(
            binaries,
            dsns,
            args.web,
            args.backup,
            args.backup_sha256,
            args.expected_workspaces,
            loopback=args.allow_insecure_loopback,
            image=args.postgres_image,
            max_age_hours=args.max_backup_age_hours,
            timeout=args.restore_limit_seconds,
            key=os.getenv("SCARLET_SERVER_SHA256"),
            bundle=os.getenv("SCARLET_WEB_SHA256"),
            expected_latest=args.expected_latest,
        )
        print(json.dumps(report, indent=2))
    except DrillError as e:
        sys.exit(str(e))
    except OSError:
        sys.exit("could not read release artifact")


if __name__ == "__main__":
    main()
