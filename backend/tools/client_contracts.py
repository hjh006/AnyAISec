"""Offline migration and client preflight. Reads templates only, never calls an API."""

import argparse
import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
REGISTRY = ROOT / "internal/httpapi/testdata/contracts/lifecycle.json"
GUIDE = ROOT.parent / "docs/client-contracts.md"
CLIENTS = REGISTRY.parent / "clients.json"
SESSIONS = REGISTRY.parent / "sessions.txt"
SESSION_ROLE = "工作区会话，按操作复核成员权限"
PATTERN = re.compile(r"(?:GET|POST|PUT|DELETE|PATCH) /(?:api/v1|scim/v2)/[a-zA-Z0-9_{}./-]+")


def transitions():
    items = json.loads(REGISTRY.read_text(encoding="utf-8"))
    if not isinstance(items, list) or not items:
        raise ValueError("missing lifecycle register")
    result = {}
    targets = {}
    fields = {"route", "expectedStatus", "replacement", "role", "component", "minimumProtocol", "guidance"}
    for entry in items:
        if (
            not isinstance(entry, dict)
            or set(entry) != fields
            or any(
                not isinstance(entry[k], str) or not entry[k].strip()
                for k in fields - {"expectedStatus", "replacement"}
            )
            or not PATTERN.fullmatch(entry["route"])
            or entry["route"] in result
            or entry["expectedStatus"] not in (410, 503)
            or not isinstance(entry["replacement"], str)
        ):
            raise ValueError("invalid or duplicate lifecycle entry")
        target = entry["replacement"]
        if target:
            spec = (entry["minimumProtocol"], entry["role"])
            if not PATTERN.fullmatch(target) or targets.setdefault(target, spec) != spec:
                raise ValueError("inconsistent migration target")
        elif entry["minimumProtocol"] != "停用":
            raise ValueError("retired client lacks a migration target")
        result[entry["route"]] = entry
    return result


def client_profiles(registry):
    """Map every supported template to exactly one credential family."""
    active = {}
    targets = {e["replacement"]: e for e in registry.values() if e["replacement"]}

    def add(route, role, component, protocols, service, session=False):
        if (
            not isinstance(route, str)
            or not PATTERN.fullmatch(route)
            or route in active
            or route in registry
            or service not in ("api", "ingest")
            or not isinstance(role, str)
            or not role.strip()
            or not isinstance(component, str)
            or not component.strip()
            or not isinstance(protocols, list)
            or not protocols
            or any(
                not isinstance(v, str) or v not in ("results-v1", "results-v2", "OIDC", "SCIM 2.0", "v1")
                for v in protocols
            )
            or len(set(protocols)) != len(protocols)
        ):
            raise ValueError("invalid or duplicate client profile")
        active[route] = dict(
            role=role, component=component, protocols=protocols, service=service, session=session
        )

    for group in json.loads(CLIENTS.read_text(encoding="utf-8")):
        if (
            not isinstance(group, dict)
            or set(group) != {"role", "component", "protocols", "service", "routes"}
            or not isinstance(group["routes"], list)
            or not group["routes"]
        ):
            raise ValueError("incomplete client profile")
        for route in group["routes"]:
            add(route, group["role"], group["component"], group["protocols"], group["service"])
    for route in SESSIONS.read_text(encoding="utf-8").splitlines():
        if " /api/v1/workspaces/{slug}/" not in route:
            raise ValueError("unexpected session route")
        entry = targets.get(route, {})
        add(
            route,
            entry.get("role", SESSION_ROLE),
            entry.get("component", "工作区控制台"),
            ["v1"],
            "api",
            True,
        )
    for target, entry in targets.items():
        if target not in active:
            raise ValueError("missing migration target")
        label = entry["minimumProtocol"]
        if label.split(" ")[0] != active[target]["protocols"][0]:
            raise ValueError("minimum protocol and migration target disagree")
        active[target]["legacyLabel"] = label
    return active


def supported(profile, service=None, protocol=None):
    if service not in (None, "all", "api", profile["service"]):
        return False
    return protocol is None or protocol in profile["protocols"] or protocol == profile.get("legacyLabel")


def render(registry):
    active = client_profiles(registry)
    sessions = sum(p["session"] for p in active.values())
    lines = [
        "# 接入兼容清单",
        "",
        "接入清单位于 `backend/internal/httpapi/testdata/contracts`。`lifecycle.json` 维护旧入口，"
        "`clients.json` 维护节点及身份接入，`sessions.txt` 登记工作区会话路由。更新后执行 "
        "`python3 backend/tools/client_contracts.py --write-guide`。CI 会对照实际注册的路由、服务范围和 HTTP 响应。",
        "",
        f"当前登记 {len(active)} 条标准入口，其中 {sessions} 条使用工作区会话。另有 {len(registry)} 条旧入口或可选能力。"
        "控制台操作还受具体角色、资源范围和审批要求限制。清单只用于接入预检，不授予访问权。",
        "",
        "旧路径列的状态码以具备相应权限的标准部署为准。认证或授权不足时可能先返回 401 或 403。"
        "角色和协议适用于迁移后的入口。控制台会话需要可信 Origin，节点只携带对应的凭据。"
        "机器接口的版本协商和信封格式见[结果协议](result-only-backend.md)。",
        "",
        "回归清单维护在 `backend/internal/httpapi/testdata/contracts/required.txt`。运行 "
        "`python3 backend/tools/http_contracts.py` 前请配置专用测试库 `PLUME_STORE_TEST_DSN`。"
        "逐条检查成功、无效凭据、工作区隔离和适用的角色或输入边界。"
        "可选 `--report` 只记录路由模板、所属服务、源文件位置和状态次数。",
        "",
        "离线自检可执行 `python3 backend/tools/client_contracts.py --check 'POST /api/v1/runtime/otlp/results'`。"
        "可重复传入 `--check`，只填写方法和精确路由模板。遇到旧入口、未知模板或错误协议时返回非零。"
        "自检不发送网络请求。`--service ingest` 限定独立接入进程，`api` 与 `all` 也能接收节点请求。"
        "`--protocol` 使用下表中的单个版本标签。`v1` 表示现行路径或结果信封，只有要求协议协商的接口才设置对应请求头。",
        "",
        "`--list` 列出全部标准入口，可按服务和协议过滤。例如核对分类模型采用节点可执行下列命令。",
        "",
        "```sh",
        "python3 backend/tools/client_contracts.py --service ingest --protocol results-v2 "
        "--check 'POST /api/v1/classification-delivery-agent/models/receipts'",
        "```",
        "",
        "## 旧路径与迁移",
        "",
        "| 旧路径 | 标准响应 | 迁移入口 | 授权主体 | 组件 | 最低协议 | 说明 |",
        "|---|---|---|---|---|---|---|",
    ]
    for route, c in sorted(registry.items()):
        status = "410 已停用" if c["expectedStatus"] == 410 else "503 未挂载"
        target = "无" if not c["replacement"] else "`" + c["replacement"] + "`"
        lines.append(
            f"| `{route}` | {status} | {target} | {c['role']} | {c['component']} | "
            f"{c['minimumProtocol']} | {c['guidance']} |"
        )
    lines.extend(
        [
            "",
            "## 节点及身份接入",
            "",
            "| 路由模板 | 授权主体 | 组件 | 可用服务 | 支持协议 |",
            "|---|---|---|---|---|",
        ]
    )
    for pattern, p in sorted(active.items()):
        if p["session"]:
            continue
        services = "api、ingest、all" if p["service"] == "ingest" else "api、all"
        lines.append(
            f"| `{pattern}` | {p['role']} | {p['component']} | {services} | {'、'.join(p['protocols'])} |"
        )
    return "\n".join(lines) + "\n"


def verify(stats):
    registry = transitions()
    failures = []
    active = client_profiles(registry)
    for route in sorted(set(active) | set(registry) | set(stats)):
        if route not in stats:
            failures.append(f"{route} is no longer registered")
        elif route not in active and route not in registry:
            failures.append(f"{route} has no client profile")
        elif route in active:
            if stats[route].get("Ingest") != (active[route]["service"] == "ingest"):
                failures.append(f"{route} does not match the ingestion allowlist")
            if active[route]["session"]:
                observed = stats[route].get("Status", {})
                if not observed.get("401") or not observed.get("404"):
                    failures.append(f"{route} lacks invalid-session or tenant isolation evidence")
    if GUIDE.read_text(encoding="utf-8") != render(registry):
        failures.append("outdated docs/client-contracts.md")
    for route, entry in registry.items():
        responses = stats.get(route, {}).get("Status", {})
        if not responses.get(str(entry["expectedStatus"])):
            failures.append(f"{route} lacks expected {entry['expectedStatus']}")
        if entry["expectedStatus"] == 410 and any(x.startswith("2") for x in responses):
            failures.append(f"{route} accepted a retired request")
        target = entry["replacement"]
        if target and (target not in stats or target in registry):
            failures.append(f"{route} points to unavailable {target}")
    for route, response in stats.items():
        observed = response.get("Status", {})
        if (
            not observed
            or any(
                not re.fullmatch(r"[2-5][0-9]{2}", code) or type(n) is not int or n < 1
                for code, n in observed.items()
            )
            or response.get("Hits") != sum(observed.values())
        ):
            failures.append(f"{route} has unaccounted HTTP responses")
        if route in registry:
            continue
        if route.endswith("/oidc/start") or route.endswith("/oidc/callback"):
            expected = "302" if route.endswith("/start") else "303"
            if not observed.get(expected):
                failures.append(f"{route} missing expected redirect {expected}")
        elif not any(code.startswith("2") and n for code, n in observed.items()):
            failures.append(f"{route} lacks a 2xx integration example")
    return failures


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write-guide", action="store_true")
    parser.add_argument("--check", action="append", default=[], metavar="METHOD /api/v1/...")
    parser.add_argument("--protocol", help="accepted protocol label from the manifest")
    parser.add_argument("--service", choices=("all", "api", "ingest", "worker"))
    parser.add_argument("--list", action="store_true", help="show supported client templates")
    args = parser.parse_args()
    registry = transitions()
    if args.write_guide:
        GUIDE.write_text(render(registry), encoding="utf-8")
    if not args.check and not args.write_guide and not args.list:
        parser.error("--check, --list or --write-guide required")
    failures = 0
    profiles = client_profiles(registry)
    if args.list:
        matches = 0
        for route, entry in sorted(profiles.items()):
            if supported(entry, args.service, args.protocol):
                print(route, entry["component"], entry["role"], ",".join(entry["protocols"]), sep="\t")
                matches += 1
        if matches == 0:
            failures += 1
    for pattern in args.check:
        entry = profiles.get(pattern)
        if entry and supported(entry, args.service, args.protocol):
            print("supported", pattern, ",".join(entry["protocols"]), entry["role"], entry["component"])
        else:
            failures += 1
            if pattern in registry:
                old = registry[pattern]
                print(old["expectedStatus"], pattern, old["replacement"] or old["guidance"])
            else:
                print("unknown template, incompatible service or protocol")
    if failures:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
