"""Require a real successful HTTP response for each registered contract.

Run from any directory with PLUME_STORE_TEST_DSN pointing at a disposable
PostgreSQL database or use --scoped-server to create a throwaway cluster,
exercise restricted API and ingest roles and run local customer clients.
A temporary Go overlay instruments route registrations and, in scoped mode,
chooses the matching DB pool without changing application handlers or files.
"""

import argparse
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import tempfile

from client_contracts import verify
from drill_cluster import Cluster, DrillError, grants, require

ROOT = Path(__file__).resolve().parents[1]
HTTP = ROOT / "internal" / "httpapi"
DATA = HTTP / "testdata" / "contracts"


def scoped_database(pg, binary):
    pg.create("contracts")
    pg.create("knowledge")
    dsn = pg.dsn("contracts")
    try:
        result = subprocess.run(
            [str(binary.resolve()), "-mode", "migrate", "-allow-insecure-loopback"],
            stdin=subprocess.DEVNULL,
            capture_output=True,
            timeout=120,
            env={"PATH": os.getenv("PATH", ""), "SCARLET_DB_DSN": dsn},
        )
    except (OSError, subprocess.TimeoutExpired):
        raise DrillError("cannot run the scoped migration binary") from None
    require(not result.returncode, "scoped test migration failed")
    env = {
        "PLUME_STORE_TEST_DSN": dsn,
        "PLUME_KNOWLEDGE_TEST_DSN": pg.dsn("knowledge"),
        "PLUME_CONTRACT_SCOPED": "1",
    }
    for role in ("api", "ingest"):
        pw = secrets.token_hex(24)
        user = "drill_" + role
        pg.sql("contracts", f"CREATE ROLE {user} LOGIN PASSWORD '{pw}'", what="create test profile")
        grants(pg, "contracts", role)
        env["PLUME_CONTRACT_DSN_" + role] = pg.dsn("contracts", user, pw)
    return env


def measure(folder: Path, race: bool, environ: dict) -> dict:
    files = {
        str(HTTP / "contract_meter.go"): str(DATA / "capture.go"),
        str(HTTP / "contract_profiles.go"): str(DATA / "profiles.go"),
        str(HTTP / "contract_meter_test.go"): str(DATA / "main_test.go"),
    }
    for path in HTTP.glob("*.go"):
        if path.name.endswith("_test.go"):
            continue
        source, count = re.subn(r"\bmux\.HandleFunc\(", "measuredHandle(mux,", path.read_text())
        if path.name == "server.go":
            require(source.count("func NewWithTraffic(") == 1, "unrecognized server constructor")
            source = source.replace("func NewWithTraffic(", "func contractServer(")
        if count:
            shadow = folder / path.name
            shadow.write_text(source)
            files[str(path)] = str(shadow)
    overlay = folder / "overlay.json"
    overlay.write_text(json.dumps({"Replace": files}))
    subprocess.run(
        ["go", "test", "-count=1", "-overlay", str(overlay)]
        + (["-race"] if race else [])
        + ["./internal/httpapi"],
        env={**os.environ, **environ, "PLUME_CONTRACT_DIR": str(folder)},
        cwd=ROOT,
        check=True,
    )
    results = json.loads((folder / "tested.json").read_text())
    results.pop("/api/", None)
    return results


def passed(response: dict) -> bool:
    return any(
        code.isdigit() and 200 <= int(code) < 300 and hits > 0
        for code, hits in response.get("Status", {}).items()
    )


def missing_boundaries(pattern: str, response: dict) -> list[str]:
    """The Go fixtures assert the actor, scope, response and persistence effects.
    Independently fail the release if one of those route outcomes disappears.
    """
    observed = response.get("Status", {})
    workspace = " /api/v1/workspaces/{slug}/" in pattern
    write = not pattern.startswith("GET ")
    missing = []
    if not observed.get("401"):
        missing.append("invalid credential")
    if workspace and not observed.get("404"):
        missing.append("tenant isolation")
    if write and workspace and not observed.get("403"):
        missing.append("insufficient role")
    # An unrelated workspace is already expected to give one 404. Missing
    # resource tests must contribute a separate response to count here.
    if write and not (
        any(observed.get(c) for c in ("400", "409", "413", "415", "422"))
        or observed.get("404", 0) > int(workspace)
    ):
        missing.append("invalid input, missing resource or conflicting state")
    return missing


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--report", type=Path, help="Optional status counts by template")
    parser.add_argument("--race", action="store_true")
    parser.add_argument(
        "--scoped-server",
        type=Path,
        help="use this migration binary and a fresh isolated PostgreSQL with separate runtime logins",
    )
    parser.add_argument("--postgres-image", default="postgres:18")
    args = parser.parse_args()
    if not args.scoped_server and not os.environ.get("PLUME_STORE_TEST_DSN"):
        parser.error("PLUME_STORE_TEST_DSN is required for integration tests")
    required = (DATA / "required.txt").read_text().splitlines()
    if not required or len(set(required)) != len(required):
        parser.error("missing or duplicate contracts")
    with tempfile.TemporaryDirectory(prefix="http-contracts-") as directory:
        try:
            if args.scoped_server:
                with Cluster(publish=True, image=args.postgres_image) as pg:
                    env = scoped_database(pg, args.scoped_server)
                    binary_dir = Path(directory) / "agents"
                    binary_dir.mkdir(mode=0o700)
                    subprocess.run(
                        [
                            "go",
                            "build",
                            "-trimpath",
                            "-o",
                            str(binary_dir),
                            "./cmd/result-projector",
                            "./cmd/classification-delivery-agent",
                            "./cmd/event-bridge",
                            "./cmd/ai-document-file-source",
                            "./cmd/aidr-collector",
                        ],
                        check=True,
                        cwd=ROOT,
                    )
                    env["PLUME_CONTRACT_BIN"] = str(binary_dir)
                    stats = measure(Path(directory), args.race, env)
            else:
                stats = measure(Path(directory), args.race, {"PLUME_CONTRACT_SCOPED": "0"})
        except DrillError as e:
            raise SystemExit(str(e)) from None
        except subprocess.CalledProcessError as e:
            raise SystemExit(f"HTTP contract build or test failed (status {e.returncode})") from None
    if args.report:
        args.report.write_text(json.dumps(stats, indent=2, sort_keys=True) + "\n")
    failures = [pattern for pattern in required if not passed(stats.get(pattern, {}))]
    print(
        f"{len(required) - len(failures)}/{len(required)} required routes returned 2xx."
        f" {len(stats)} registered routes inspected."
    )
    for pattern in failures:
        print(pattern, stats.get(pattern, {}).get("Status", "not registered"))
    gaps = {p: missing_boundaries(p, stats.get(p, {})) for p in required}
    print(f"{sum(not v for v in gaps.values())}/{len(required)} access and boundary contracts verified.")
    for pattern, missing in gaps.items():
        if missing:
            print(pattern, ", ".join(missing))
    lifecycle_errors = verify(stats)
    for reason in lifecycle_errors:
        print(reason)
    if failures or any(gaps.values()) or lifecycle_errors:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
