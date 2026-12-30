"""可复现的计划、证据与发布判定。受信任务从冻结输入重新构造计划。"""
from collections import Counter
import math
import re
from statistics import median

from suites import SUITES

from common import DIGEST, HERE, SHA, canonical, fingerprint, read, require, run_link, write

CASES = read(HERE / "policy/cases.json")
PERF = read(HERE / "policy/performance.json")
STATES = ("FAIL", "UNVERIFIED", "MANUAL_REQUIRED", "PASS", "NOT_APPLICABLE")
MANUAL = ("accounts", "external")
ALLOWED_REASONS = {"OK", "ASSERTION", "MISSING", "SKIPPED", "NO_MATCH", "TIMEOUT", "DEPENDENCY",
                   "INFRASTRUCTURE", "CDC_UNAVAILABLE", "INCOMPARABLE", "NO_THRESHOLD",
                   "INSUFFICIENT_SAMPLES", "REGRESSION", "NOT_SELECTED", "AWAITING_REVIEW",
                   "REJECTED", "MISSING_RECEIPT", "UNMAPPED", "INVALID", "SCOPE_GAP", "CLEANUP"}


def plan(scope, identity, meta, policy=None):
    require(identity["sha"] == meta["sha"] == scope["sha"] and re.fullmatch(SHA, meta["sha"]), "候选 SHA 不符")
    require(identity["previous"] == scope["previous"] and identity["version"] == scope["version"]
            and re.fullmatch("sha256:" + DIGEST, identity["image_digest"])
            and re.fullmatch(DIGEST, identity["pages_sha256"]), "候选产物缺失")
    require(meta["mode"] in ("release", "rehearsal", "replay") and all(type(meta[k]) is int and meta[k] > 0
            for k in ("attempt", "run_id")), "运行标识错误")
    selected = {}

    def add(reason, *cases):
        for case in cases:
            require(case in CASES, "未知用例")
            selected.setdefault(case, []).append(reason)

    add("候选必测", "contract", "restore", "migration", "cleanup", "smoke", "accounts")
    for req in scope["requirements"]:
        require(req["phase"] in ("deploy", "publish", "enable"), "关口错误")
        add(req["id"], *req["cases"])
        if req["performance"]:
            add(req["id"], "performance")
    paths = scope["paths"]
    rules = [
        (r"^(pkg/|cmd/|go\.|Dockerfile|migrations/)", "后端与数据", ["like", "share", "private", "replay", "message", "fallback", "rollback"]),
        (r"^(web/|pkg/|cmd/|docs/api/)|frontend-api\.md$", "跨端契约", ["browser", "vitest"]),
        (r"search|elasticsearch|aiagent", "搜索权限", ["search"]),
        (r"aiagent|reply", "回复会话", ["reply"]),
        (r"moderation", "审核边界", ["moderation", "window", "member", "comment"]),
        (r"connector|deploy/ansible/group_vars|kafka-connect|cdc", "同步链路", ["cdc"]),
        (r"redpanda|cache_|_repo_pg|_searcher|migrations/|post_stats|loadtest/", "关键路径", ["performance"]),
        (r"^(\.github/|scripts/|Makefile)", "流程规则", ["workflow"]),
    ]
    for pattern, reason, cases in rules:
        if any(re.search(pattern, p) for p in paths):
            add(reason, *cases)
    if scope["gaps"]:
        add("范围缺口", "like", "replay", "share", "private", "message", "fallback", "rollback", "browser", "vitest")
    if not paths or any(not re.match(r"^(?:web/|cmd/|pkg/|docs/|configs/|deploy/|scripts/|migrations/|\.github/|\.agents/|\.claude/|go\.|Makefile|Dockerfile|[^/]+\.md$)", p) for p in paths):
        add("未知或重部署范围", "like", "replay", "share", "private", "fallback", "message", "rollback", "vitest", "browser")
    if "web_check" in selected:
        add("前端覆盖率", "vitest")
    if "integration" in selected:
        add("全量集成栈", "search")
    if identity["web"]:
        add("静态包", "browser", "vitest")
    policy = policy or PERF
    key = {"identity": identity, "scope": fingerprint(scope), "selected": selected,
           "rules": fingerprint(CASES), "performance": policy, "revision": 1}
    return {**key, "run": meta, "candidate_id": fingerprint(identity), "plan_id": fingerprint(key)}


def compare(experiment, policy):
    """先查量纲、数据规模和充分性，再比较绝对值与相对回归。"""
    a, b = experiment["baseline"], experiment["candidate"]
    if not a.get("environment") or a["environment"] != b.get("environment") or a["environment"]["profile"] != policy["profile"]:
        return "UNVERIFIED", "INCOMPARABLE", {}
    metrics = ("p50_ms", "p95_ms", "p99_ms", "rps", "error_rate", "cpu_percent", "rss_mib")
    for arm in (a, b):
        if len(arm["rounds"]) != policy["rounds"]:
            return "UNVERIFIED", "INSUFFICIENT_SAMPLES", {}
        for row in arm["rounds"]:
            if row["samples"] < policy["min_samples"] or row["dropped"] or row["rps"] <= 0:
                return "UNVERIFIED", "INSUFFICIENT_SAMPLES", {}
            require(all(type(row[k]) in (int, float) and math.isfinite(row[k]) and row[k] >= 0 for k in metrics)
                    and row["p50_ms"] <= row["p95_ms"] <= row["p99_ms"] and row["error_rate"] <= 1, "指标无效")
    values = [{k: median(row[k] for row in arm["rounds"]) for k in metrics} for arm in (a, b)]
    delta = {k: values[1][k] - values[0][k] for k in metrics}
    for k in ("p95_ms", "rps"):
        if values[0][k] == 0:
            return "UNVERIFIED", "INCOMPARABLE", delta
        delta[k + "_ratio"] = delta[k] / values[0][k]
    limits = policy.get("thresholds")
    if not limits:
        return "UNVERIFIED", "NO_THRESHOLD", delta
    failure = (values[1]["p95_ms"] >= limits["p95_ms"] or values[1]["error_rate"] >= limits["error_rate"]
               or delta["p95_ms_ratio"] > limits["p95_increase"] or -delta["rps_ratio"] > limits["throughput_drop"])
    return ("FAIL", "REGRESSION", delta) if failure else ("PASS", "OK", delta)


def _validate_observations(case, obs):
    """不信任候选测试输出。只接收各适配器产生的字段和有界的结构化数值。"""
    fields = {
        "contract": "health ready category anonymous", "restore": "old_api previous_pages",
        "migration": "before after old_write upgrade new_write replay dirty",
        "browser": "oauth_stub follow message share invite old_client auxiliary_errors blocked_editor_assets",
        "vitest": "total passed skipped", "workflow": "tests exit", "cleanup": "remaining",
        "cdc": "limit_seconds authority created created_ms updated updated_ms deleted deleted_ms",
        "smoke": "api pages attempt", "accounts": "approved challenge approval",
        "external": "approved challenge approval", "performance": "baseline candidate",
    }
    fields.update({name: "commands output_sha256" for name in SUITES})
    fields.update(integration="passed skipped events_sha256", web_check="coverage build")
    require(isinstance(obs, dict) and set(obs) <= set(fields.get(case, "test pass events events_sha256 exit").split()),
            "观察值包含非白名单字段")

    def inspect(value):
        if isinstance(value, dict):
            for key, nested in value.items():
                require(re.fullmatch(r"[a-z][a-z0-9_]{0,40}", key), "非法指标名")
                inspect(nested)
        elif isinstance(value, list):
            require(len(value) < 100, "采样轮次超限")
            for nested in value:
                inspect(nested)
        elif isinstance(value, str):
            require(re.fullmatch(r"(?:ghcr\.io/l0sgai/qubar@)?sha256:[a-f0-9]{64}|[A-Za-z0-9_./:-]{1,150}", value)
                    and not re.search(r"(?i)secret|password|token|bearer|gh[pousr]_|github_pat_|https?://", value),
                    "非法观察值")
        else:
            require(type(value) in (bool, float, int) and math.isfinite(value), "非法指标类型")
    inspect(obs)


def receipt(plan, case, reason, observations=None):
    require(case in plan["selected"] and reason in ALLOWED_REASONS, "未知证据类型")
    _validate_observations(case, observations or {})
    row = {"key": fingerprint([plan["plan_id"], plan["run"], case]), "case": case,
           "reason": reason, "observed": observations or {}}
    return {**row, "sha256": fingerprint(row)}


def verdict(plan, case, row):
    if not row:
        return ("MANUAL_REQUIRED", "AWAITING_REVIEW") if case in MANUAL else ("UNVERIFIED", "MISSING")
    require(row == receipt(plan, case, row["reason"], row["observed"]), "过期、篡改或跨候选的回执")
    reason, obs = row["reason"], row["observed"]
    if reason in ("REJECTED", "ASSERTION", "CLEANUP"):
        return "FAIL", reason
    if reason != "OK":
        return "UNVERIFIED", reason
    if case == "performance":
        require(obs["candidate"]["image"].split("@")[-1] == plan["identity"]["image_digest"] and
                obs["baseline"]["image"].split("@")[-1] == plan["identity"]["previous_image"], "性能制品不符")
        return compare(obs, plan["performance"])[:2]
    if CASES[case][1] in ("unit", "pg", "es"):
        valid = obs.get("test") == CASES[case][3] and obs.get("exit") == 0 and obs.get("pass") is True
    elif case in SUITES:
        valid = (type(obs.get("commands")) is int and obs["commands"] == len(SUITES[case])
                 and bool(re.fullmatch(DIGEST, obs.get("output_sha256", ""))))
    elif case == "integration":
        valid = (type(obs.get("passed")) is int and obs["passed"] > 0 and obs.get("skipped") == 0
                 and bool(re.fullmatch(DIGEST, obs.get("events_sha256", ""))))
    elif case == "web_check":
        valid = obs.get("coverage") is True and obs.get("build") is True
    elif case == "vitest":
        valid = obs.get("passed", 0) > 0 and obs["passed"] == obs.get("total") and obs.get("skipped") == 0
    elif case == "workflow":
        valid = obs.get("tests", 0) > 0 and obs.get("exit") == 0
    else:
        expected = {
            "contract": {"health": 200, "ready": 200, "category": 200, "anonymous": 401},
            "restore": {"old_api": True, "previous_pages": True},
            "migration": {"old_write": True, "upgrade": True, "new_write": True, "replay": True, "dirty": False},
            "browser": {"oauth_stub": True, "follow": True, "message": True, "share": True, "invite": True, "old_client": True},
            "cleanup": {"remaining": 0}, "cdc": {"created": True, "updated": True, "deleted": True},
            "accounts": {"approved": True, "challenge": challenge(plan)},
            "smoke": {"api": True, "pages": True, "attempt": plan["run"]["attempt"]},
            "external": {"approved": True, "challenge": challenge(plan) + "/external"}
        }[case]
        valid = all(canonical(obs.get(k)) == canonical(v) for k, v in expected.items())
    return ("PASS", "OK") if valid else ("UNVERIFIED", "MISSING_RECEIPT")


def challenge(plan):
    m = plan["run"]
    return f"qubar/{m['run_id']}/{m['attempt']}/{plan['plan_id'][:16]}/accounts-v1"


def report(scope, plan, evidence):
    require(fingerprint(scope) == plan["scope"], "来源已变化")
    indexed = {e["case"]: e for e in evidence}
    require(len(indexed) == len(evidence) and indexed.keys() <= plan["selected"].keys(), "重复或额外回执")
    checks = {}
    for case, (expect, *_) in CASES.items():
        selected = plan["selected"].get(case)
        state, reason = verdict(plan, case, indexed.get(case)) if selected else ("NOT_APPLICABLE", "NOT_SELECTED")
        checks[case] = {"expected": expect, "result": state, "reason": reason,
                        "selected_by": selected or ["路径与条款均未选中，策略 " + plan["rules"][:12]],
                        "evidence": indexed.get(case, {}).get("sha256"),
                        "observed": indexed.get(case, {}).get("observed", {})}
    phases = {"deploy": [], "publish": [], "enable": []}
    requirements = []
    missing_sample = False
    for req in scope["requirements"]:
        cases = req["cases"]
        state = min((checks[c]["result"] for c in cases), key=STATES.index, default="UNVERIFIED")
        reason = next((checks[c]["reason"] for c in cases if checks[c]["result"] == state), "UNMAPPED")
        # 混合条款的自动回归不能证明真实抽检已完成。保留自动失败原因，
        # 独立的人工启用条款（#421、#387）仍按原来的 MANUAL_REQUIRED 判定。
        if req["phase"] == "enable" and len(cases) > 1 and "external" in cases and "external" not in indexed:
            missing_sample = True
            if state == "MANUAL_REQUIRED":
                state, reason = "UNVERIFIED", "MISSING_RECEIPT"
        requirements.append({**req, "result": state, "reason": reason,
                             "evidence": [checks[c]["evidence"] for c in cases if checks[c]["evidence"]]})
        if state != "PASS":
            phases[req["phase"]].append(req["id"])
    if missing_sample:
        checks["external"].update(result="UNVERIFIED", reason="MISSING_RECEIPT")
    phases["deploy"].extend(scope["gaps"])
    if scope["changes"] and not requirements and not scope["gaps"] and any(r.get("issue") for r in scope["changes"].values()):
        phases["deploy"].append("NO_REQUIREMENTS")
    # 所有自动用例独立阻断部署，即使选中它的条款在发布后复核。
    for case in plan["selected"]:
        phase = "publish" if case in ("accounts", "smoke") else "enable" if case == "external" else "deploy"
        if checks[case]["result"] != "PASS":
            phases[phase].append(case)
    gates, blocked = {}, []
    for phase, failures in phases.items():
        blocked = blocked + failures
        gates[phase] = {"allow": not blocked, "blocking": blocked}
    count = Counter(r["result"] for r in requirements)
    summary = {s: count[s] for s in STATES}
    summary.update(total=len(requirements), mapped=sum(bool(r["cases"]) for r in requirements),
                   selected=len(plan["selected"]), executed=sum(e["reason"] in ("OK", "ASSERTION") for e in evidence))
    performance = checks["performance"]["observed"]
    if performance and checks["performance"]["reason"] in ("OK", "NO_THRESHOLD", "REGRESSION"):
        performance = {**performance, "delta": compare(performance, plan["performance"])[2]}
    result = {"schema_version": 1, **plan, "requirements": requirements, "checks": checks, "gates": gates,
              "summary": summary, "performance_results": performance, "gaps": scope["gaps"],
              "consistency": {c: checks[c] for c in ("like", "replay", "message", "share", "cdc", "migration")},
              "sources": scope["sources"], "deliveries": scope["changes"], "evidence": evidence,
              "risks": [f["risks"] for f in scope["fragments"].values()],
              "reproduce": {"base": scope["previous_sha"], "head": scope["sha"], "mode": "isolated"},
              "manual": [c for c in plan["selected"] if c in MANUAL],
              "unverified": [c for c, v in checks.items() if v["result"] == "UNVERIFIED"]}
    browser = checks["browser"]["observed"]
    for metric, label in (("blocked_editor_assets", "编辑器外部 CDN 资源被隔离网络拦截"),
                          ("auxiliary_errors", "旁路推荐或列表请求返回服务端错误")):
        if browser.get(metric):
            result["unverified"].append("browser." + metric)
            result["risks"].append(f"UNVERIFIED · {label}，共 {browser[metric]} 次。")
    schema = read(HERE / "policy/report.schema.json")
    require(set(schema["required"]) <= result.keys() and len(requirements) == len({r["id"] for r in requirements})
            and all(r["source"] in scope["sources"] and r["result"] in STATES for r in requirements),
            "报告缺少必要信息或条款重复")
    return result


def markdown(data):
    run, ident = data["run"], data["identity"]
    lines = [f"# {ident['version']} 验收报告 · {run['mode']}", "", f"提交 `{ident['sha']}`，计划 `{data['plan_id']}`",
             f"镜像 `{ident['image_digest']}`，Pages `{ident['pages_sha256']}`",
             "运行 " + (run_link(run) if run["mode"] == "release" else f"本地第 {run['attempt']} 轮"),
             "", "## 覆盖与门槛", canonical(data["summary"])]
    for phase, gate in data["gates"].items():
        lines.append(f"- {phase} " + ("满足" if gate["allow"] else "阻断 " + ", ".join(gate["blocking"])))
    lines += ["", "## 需求与证据", "", "| 条款 | 预期 | 检查 | 结论 | 原因 |", "|---|---|---|---|---|"]
    for req in data["requirements"]:
        link = data["sources"][req["source"]]["url"]
        lines.append(f"| [{req['id']}]({link}) | {req['expected']} | {', '.join(req['cases']) or '待映射'} | "
                     f"{req['result']} | {req['reason']} |")
    lines += ["", "## 实测与未验证项", "", "| 用例 | 预期 | 结论 | 原因 | 实测 / 证据索引 |", "|---|---|---|---|---|"]
    for name, row in data["checks"].items():
        observed = canonical(row["observed"]) if name != "performance" else "见下表"
        lines.append(f"| {name} | {row['expected']} | {row['result']} | {row['reason']} | "
                     f"`{observed}` {(row['evidence'] or '')[:12]} |")
    lines.extend(["", "## 性能对照与数据一致性", "```json", canonical(data["performance_results"]), "```",
                  "一致性观察见 like、replay、message、share、cdc 和 migration 的断言及对应 JSON。"
                  "浏览器回调使用替身，真实账号和外部服务需分别验收。",
                  "", "## 复现与交接", "取上述提交和上一版，按发布手册运行隔离预演，核对计划、环境和摘要。"
                  "缺失项由对应需求维护者补映射或依赖，发布负责人核实本轮人工凭证。"])
    lines.extend(["", "```bash", f"python3 scripts/release/rehearse.py --mode isolated --base {data['reproduce']['base']} --head {ident['sha']}", "```", *data["risks"]])
    return "\n".join(lines) + "\n"


def save(folder, data):
    write(folder / "acceptance.json", data)
    write(folder / "acceptance.md", markdown(data))
    write(folder / "evidence.json", data["evidence"])
