"""无需远端权限的发布验收回归。写操作全部落在临时目录或内存替身。"""
import copy
import re
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent / "release"))
from acceptance import CASES, PERF, challenge, compare, markdown, plan, receipt, report, save, verdict
from common import ROOT, URL, block, canonical, decode, digest, fingerprint, git, read, safe, write
from rehearse import history
from scope import Sources, clauses, collect, linked, notes, validate_fragment, reviewed_dependency
from status import SNAPSHOT, events, project, render, validate
from suites import SUITES
import workflow as wf


REPLY_SAMPLE = "fb7da41f163e1485fe3a74fd0a8167e04c4e74afcde90cebe4b81355214de953"
REPLY_CHECKS = ["reply_docs", "verify", "web_check", "integration", "reply_public_topics", "reply_intent"]


def sample():
    meta = {"mode": "rehearsal", "run_id": 17, "attempt": 1, "sha": "a" * 40}
    ident = {"sha": meta["sha"], "image_digest": "sha256:" + "5" * 64, "pages_sha256": "6" * 64,
             "previous": "v1.0.0", "previous_image": "sha256:" + "1" * 64, "previous_pages": "2" * 64,
             "version": "v1.0.1", "app": True, "web": False}
    scope = {"previous": ident["previous"], "version": ident["version"], "sha": meta["sha"], "previous_sha": "b" * 40, "operation_base": "b" * 40,
             "paths": ["docs/notes.md"], "gaps": [], "changes": {}, "sources": {"issue/1": {"url": URL + "/issues/1"}},
             "fragments": {}, "withdrawn": [], "requirements": [
                 {"id": "1/1", "source": "issue/1", "cases": ["contract"], "performance": False,
                  "phase": "deploy", "expected": "匿名访问返回 401"}]}
    return scope, ident, meta


def complete(p):
    values = {"contract": dict(health=200, ready=200, category=200, anonymous=401),
              "restore": dict(previous_pages=True, old_api=True),
              "migration": dict(old_write=True, new_write=True, upgrade=True, replay=True, dirty=False),
              "cleanup": dict(remaining=0), "smoke": dict(attempt=p["run"]["attempt"], api=True, pages=True),
              "accounts": dict(challenge=challenge(p), approved=True)}
    return [receipt(p, k, "OK", obs) for k, obs in values.items()]


class Gates(unittest.TestCase):
    def setUp(self):
        self.s, self.i, self.m = sample()
        self.p = plan(self.s, self.i, self.m)
        self.rows = complete(self.p)

    def test_success_and_automatic_scope(self):
        r = report(self.s, self.p, self.rows)
        self.assertTrue(r["gates"]["publish"]["allow"])
        self.assertEqual(r["checks"]["browser"]["result"], "NOT_APPLICABLE")
        self.assertEqual(r["summary"]["PASS"], 1)
        self.assertIn("匿名访问", markdown(r))
        self.s["paths"] = ["pkg/domains/aiagent/infra/connector.go", "migrations/p.sql", "web/src/index.js"]
        self.assertTrue({"reply", "search", "like", "replay", "cdc", "performance", "browser", "vitest"}
                        <= plan(self.s, self.i, self.m)["selected"].keys())

    def test_failure_no_evidence_or_skips(self):
        for reason in ["ASSERTION", "SKIPPED", "DEPENDENCY", "TIMEOUT", "NO_MATCH", "OK"]:
            r = report(self.s, self.p, [receipt(self.p, "contract", reason)] + self.rows[1:])
            self.assertFalse(r["gates"]["deploy"]["allow"])
            self.assertEqual(r["checks"]["contract"]["result"], "FAIL" if reason == "ASSERTION" else "UNVERIFIED")
        self.assertFalse(report(self.s, self.p, [])["gates"]["publish"]["allow"])
        self.assertFalse(report(self.s, self.p, self.rows[:3] + self.rows[4:])["gates"]["deploy"]["allow"])

    def test_missing_mapping_and_external(self):
        self.s["requirements"][0]["cases"] = []
        p = plan(self.s, self.i, self.m)
        r = report(self.s, p, complete(p))
        self.assertEqual(r["summary"]["UNVERIFIED"], 1)
        self.assertFalse(r["gates"]["deploy"]["allow"])
        self.s["requirements"][0].update(cases=["external"], phase="enable")
        p = plan(self.s, self.i, self.m)
        gates = report(self.s, p, complete(p))["gates"]
        self.assertTrue(gates["publish"]["allow"])
        self.assertFalse(gates["enable"]["allow"])

    def test_post_release_sample_and_deploy_checks(self):
        # 使用实际受审条款和夹具回执验证关口，不向发布流程提供人工回执。
        bindings = read(ROOT / "scripts/release/policy/bindings.json")
        req = self.s["requirements"][0]
        req.update(id="422/9", **bindings["422"][REPLY_SAMPLE])
        for issue, key in [("421", "7bc58f55115e247f6ee0604fc3d2a51bede0d002e59274b5a36056eeb9862fd3"),
                           ("387", "131a8c5ddd6fa1431323809f63b2ea5033c9cc432fe244cb26da0b96fd2c573e")]:
            row = bindings[issue][key]
            self.assertEqual((row["phase"], row["cases"]), ("enable", ["external"]))
            self.s["requirements"].append(dict(req, id=issue + "/sample", **row))
        p = plan(self.s, self.i, self.m)
        checks = {
            "web_check": dict(coverage=True, build=True),
            "integration": dict(passed=1, skipped=0, events_sha256="1"*64),
            "vitest": dict(total=1, passed=1, skipped=0),
        }
        for case in ("verify", "reply_docs"):
            checks[case] = dict(commands=len(SUITES[case]), output_sha256="2"*64)
        for case in ("reply_public_topics", "reply_intent", "search"):
            checks[case] = dict(test=CASES[case][3], exit=0, **{"pass": True})
        rows = complete(p) + [receipt(p, k, "OK", obs) for k, obs in checks.items()]
        data = report(self.s, p, rows)
        self.assertTrue(data["gates"]["deploy"]["allow"])
        self.assertTrue(data["gates"]["publish"]["allow"])
        self.assertFalse(data["gates"]["enable"]["allow"])
        self.assertEqual(data["checks"]["external"]["result"], "UNVERIFIED")
        self.assertEqual([r["result"] for r in data["requirements"]],
                         ["UNVERIFIED", "MANUAL_REQUIRED", "MANUAL_REQUIRED"])
        self.assertIn("external", data["unverified"])
        for case in REPLY_CHECKS + ["accounts", "smoke"]:
            retained = [r for r in rows if r["case"] != case]
            for reason in (None, "ASSERTION", "SKIPPED", "OK"):
                with self.subTest(case=case, reason=reason):
                    evidence = retained + ([receipt(p, case, reason)] if reason else [])
                    gates = report(self.s, p, evidence)["gates"]
                    self.assertIn(case, gates["publish"]["blocking"])
                    self.assertEqual(gates["deploy"]["allow"], case in ("accounts", "smoke"))
                    self.assertFalse(gates["publish"]["allow"])

    def test_human_acceptance(self):
        r = report(self.s, self.p, self.rows[:-1])
        self.assertTrue(r["gates"]["deploy"]["allow"])
        self.assertFalse(r["gates"]["publish"]["allow"])
        self.assertEqual(r["checks"]["accounts"]["result"], "MANUAL_REQUIRED")
        with patch.object(wf, "api", return_value=[{"comment": challenge(self.p), "user": {"type": "User", "id": 42},
                                                  "state": "approved", "environments": [{"name": "product-acceptance"}]}]):
            wf.approval(self.m, challenge(self.p))
            with self.assertRaises(ValueError):
                wf.approval(dict(self.m, attempt=2), challenge(self.p))
        with patch.object(wf, "api", return_value=[]), self.assertRaises(ValueError):
            wf.approval(self.m, challenge(self.p))

    def test_replay_rejected(self):
        for field, value in (("attempt", 2), ("run_id", 18), ("mode", "release")):
            p = plan(self.s, self.i, dict(self.m, **{field: value}))
            with self.assertRaises(ValueError):
                report(self.s, p, self.rows)
        for field in ("image_digest", "pages_sha256"):
            p = plan(self.s, dict(self.i, **{field: self.i[field][:-1] + "9"}), self.m)
            with self.assertRaises(ValueError):
                report(self.s, p, self.rows)
        self.s["sha"] = self.i["sha"] = self.m["sha"] = "f" * 40
        with self.assertRaises(ValueError):
            report(self.s, plan(self.s, self.i, self.m), self.rows)

    def test_untrusted_inputs(self):
        for text in ("satoken: not-a-real-secret", "x@example.invalid", "::set-output", "<script>", "https://invalid/"):
            with self.assertRaises(ValueError):
                safe(text)
        self.assertEqual(linked("<!-- Closes #9 -->\n`Fixes #18`\n```sh\nCloses #12\n```\nResolves: #8"), [8])
        with self.assertRaises(ValueError):
            decode('{"ok":1,"ok":2}')
        self.s["requirements"][0]["cases"] = ["bash -c arbitrary"]
        with self.assertRaises(ValueError):
            plan(self.s, self.i, self.m)

    def test_tamper_and_duplicate(self):
        with self.assertRaises(ValueError):
            report(self.s, self.p, self.rows + self.rows)
        self.rows[0]["observed"]["anonymous"] = 200
        with self.assertRaises(ValueError):
            report(self.s, self.p, self.rows)
        self.s["sources"]["issue/1"]["sha256"] = "new"
        with self.assertRaises(ValueError):
            report(self.s, self.p, [])

    def test_reject_secrets_in_proof(self):
        for value in ({"satoken": "synthetic"}, {"category": "https://private.invalid"}, {"health": "SECRET"}):
            with self.assertRaises(ValueError):
                receipt(self.p, "contract", "OK", value)

    def test_explicit_partial_deployment(self):
        not_restored = receipt(self.p, "restore", "ASSERTION", {"previous_pages": False})
        r = report(self.s, self.p, [self.rows[0], not_restored, *self.rows[2:]])
        self.assertFalse(r["gates"]["deploy"]["allow"])
        self.assertFalse(r["gates"]["publish"]["allow"])
        self.assertEqual(r["checks"]["restore"]["result"], "FAIL")
        self.assertFalse(report(self.s, self.p, self.rows[:4])["gates"]["publish"]["allow"])

    def test_clause_extraction(self):
        self.assertEqual(clauses("### 验收标准\n- [x] 一\n  子断言\n- [ ] 二\n### 范围外\n- 三"), ["一 子断言", "二"])
        self.assertEqual(clauses("无标准"), [])
        self.assertNotEqual(clauses("### 验收标准\n- `a`"), clauses("### 验收标准\n- `b`"))

    def test_grouped_criteria(self):
        self.assertEqual(clauses("## 验收标准\r\n### 甲\r\n- [ ] 第一条\r\n#### 乙\n"
                                 "- [X] 第二条\n  说明\n### 丙\n1. 第三条\n## 范围外\n- 不能采信"),
                         ["第一条", "第二条 说明", "第三条"])
        self.assertEqual(clauses("# Acceptance Criteria\n## A\n- value\n# End\n- extra"), ["value"])

    def test_reviewed_dependency_binding(self):
        items = read(ROOT / "scripts/release/policy/dependencies.json")
        self.assertEqual(set(items), {"297", "300", "334"})
        for number, item in items.items():
            pr = dict(number=int(number), merged_at="now", user={"login": "dependabot[bot]"},
                      merge_commit_sha=item["merge"], base=dict(ref="develop", repo=dict(full_name="l0sgAi/qubar")),
                      head=dict(sha=item["head"], repo=dict(full_name="l0sgAi/qubar")))
            members = item["commits"]
            changed = {sha: set(item["paths"]) for sha in members}
            self.assertEqual(reviewed_dependency(pr, members, changed), 400)
            self.assertIsNone(reviewed_dependency(dict(pr, number=999999), members, changed))
            for other in [dict(pr, user={"login": "other"}), dict(pr, merge_commit_sha="f"*40),
                          dict(pr, head=dict(pr["head"], sha="f"*40)), dict(pr, merged_at=None),
                          dict(pr, base=dict(pr["base"], ref="main")),
                          dict(pr, head=dict(pr["head"], repo={"full_name": "other/qubar"}))]:
                with self.assertRaises(ValueError):
                    reviewed_dependency(other, members, changed)
            with self.assertRaises(ValueError):
                reviewed_dependency(pr, ["f"*40], changed)
            changed[members[0]].add("pkg/not-a-dependency.go")
            with self.assertRaises(ValueError):
                reviewed_dependency(pr, members, changed)

    def test_suite_receipts(self):
        req = self.s["requirements"][0]
        req["cases"] = ["verify", "integration", "web_check"]
        p = plan(self.s, self.i, self.m)
        for case, obs in [("verify", {"commands": 0, "output_sha256": "1"*64}),
                          ("integration", {"passed": 1, "skipped": 1, "events_sha256": "2"*64}),
                          ("web_check", {"coverage": False, "build": True})]:
            data = report(self.s, p, [receipt(p, case, "OK", obs)])
            self.assertEqual(data["checks"][case]["result"], "UNVERIFIED")

    def test_binding_integrity(self):
        bindings = read(ROOT / "scripts/release/policy/bindings.json")
        for issue, rows in bindings.items():
            for key, row in rows.items():
                self.assertRegex(key, "^[0-9a-f]{64}$")
                self.assertTrue(safe(row["expected"]))
                self.assertTrue(row["cases"] and set(row["cases"]) <= CASES.keys(), issue)
                if (issue, key) == ("422", REPLY_SAMPLE):
                    self.assertEqual(row["phase"], "enable")
                    self.assertCountEqual(row["cases"], REPLY_CHECKS + ["external"])
                elif row.get("phase") == "enable":
                    self.assertEqual(row["cases"], ["external"])
        for case in CASES.values():
            if len(case) == 4:
                self.assertRegex(case[3], r"^Test\w+$")
                self.assertTrue(any("func " + case[3] + "(" in f.read_text()
                                    for f in (ROOT / "pkg" / case[2]).glob("*_test.go")), case[3])

    def test_named_test_receipts(self):
        # 即使本轮未选中，也要保证每个登记的 Go 测试名能原样通过采集与复核。
        named = {key: spec[3] for key, spec in CASES.items() if len(spec) == 4}
        self.assertIn("account_issue", named)
        self.s["requirements"][0]["cases"] = list(named)
        p = plan(self.s, self.i, self.m)
        for case, name in named.items():
            with self.subTest(case=case, name=name):
                obs = {"test": name, "exit": 0, "pass": True, "events": 2, "events_sha256": "a" * 64}
                row = receipt(p, case, "OK", obs)
                self.assertEqual(verdict(p, case, row), ("PASS", "OK"))

    def test_reject_unsafe_or_mismatched_test_name(self):
        case = "account_issue"
        self.s["requirements"][0]["cases"] = [case]
        p = plan(self.s, self.i, self.m)
        with self.assertRaisesRegex(ValueError, "非法观察值"):
            receipt(p, case, "OK", {"test": "TestSessionToken"})
        row = receipt(p, case, "OK", {"test": "TestOther", "exit": 0, "pass": True})
        self.assertEqual(verdict(p, case, row), ("UNVERIFIED", "MISSING_RECEIPT"))

    def test_performance(self):
        policy = dict(PERF, thresholds=dict(p95_ms=200, p95_increase=0.10, throughput_drop=0.1, error_rate=0.01))
        row = dict(samples=2000, p50_ms=20, p95_ms=100, p99_ms=180, error_rate=0, rps=35,
                   cpu_percent=20, rss_mib=40, dropped=0)
        arm = {"environment": {"profile": PERF["profile"]}, "rounds": [row] * 3}
        data = {"baseline": arm, "candidate": copy.deepcopy(arm)}
        self.assertEqual(compare(data, dict(PERF, thresholds=None))[:2], ("UNVERIFIED", "NO_THRESHOLD"))
        self.assertEqual(compare(data, policy)[0], "PASS")
        data["candidate"]["rounds"][0]["p95_ms"] = 125
        self.assertEqual(compare(data, policy)[:2], ("FAIL", "REGRESSION"))
        data["candidate"]["rounds"].pop()
        self.assertEqual(compare(data, policy)[1], "INSUFFICIENT_SAMPLES")
        data["candidate"]["environment"]["cpu"] = "other"
        self.assertEqual(compare(data, policy)[1], "INCOMPARABLE")

    def test_category_read_limits(self):
        row = dict(samples=1000, p50_ms=20, p95_ms=50, p99_ms=110, error_rate=0,
                   rps=30, cpu_percent=20, rss_mib=40, dropped=0)
        def arm(**overrides):
            return dict(environment={"profile": "category-read-v1"}, rounds=[dict(row, **overrides)] * 3)

        for baseline, candidate, reason in [
            (arm(), arm(p95_ms=60, rps=27, error_rate=0.009), "OK"),
            (arm(), arm(p95_ms=60.01), "REGRESSION"),
            (arm(), arm(rps=26.99), "REGRESSION"),
            (arm(), arm(error_rate=0.01), "REGRESSION"),
            (arm(p95_ms=95), arm(p95_ms=100), "REGRESSION"),
            (arm(p95_ms=95), arm(p95_ms=99.99), "OK"),
            (arm(), arm(dropped=1), "INSUFFICIENT_SAMPLES"),
            (arm(samples=999), arm(), "INSUFFICIENT_SAMPLES"),
        ]:
            with self.subTest(candidate=candidate):
                self.assertEqual(compare(dict(baseline=baseline, candidate=candidate), PERF)[1], reason)

    def test_outputs(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp)
            data = report(self.s, self.p, self.rows)
            save(path, data)
            self.assertEqual(read(path / "acceptance.json"), data)
            self.assertEqual((path / "acceptance.md").read_text(), markdown(data))
            self.assertEqual(read(path / "evidence.json"), self.rows)


class Scope(unittest.TestCase):
    def test_real_history(self):
        first = history("v0.10.0", "v0.10.1")
        self.assertEqual(first["changes"]["315"]["prs"], [319, 325])
        # 两条普通提交及同步 develop 时相对双亲均有差异的合并内容。
        self.assertEqual({c[:7] for c in first["changes"]["315"]["commits"]}, {"19e4fad", "4a797ce", "3ab5eb7"})
        self.assertEqual(len(first["requirements"]), 2)
        second = history("v0.10.1", "9d16bf582d2eaf23e2a9eea854061e9ee44a26e0")
        self.assertEqual(set(second["changes"]), {"316", "327"})
        self.assertEqual(second["changes"]["327"]["prs"], [328, 329])
        self.assertTrue(second["changes"]["316"]["prior_ops"])
        self.assertFalse(second["changes"]["327"]["prior_ops"])
        self.assertNotIn("389", second["changes"])
        self.assertTrue(any("moderation" in r["cases"] for r in second["requirements"]))

    def test_merged_implementation_lookup(self):
        src = Sources(read(ROOT / "scripts/release/fixtures/history.json"))
        pr = src.get("pulls/328")
        title = "Merge pull request #328 from implementation"
        self.assertEqual(src.pulls(pr["merge_commit_sha"], title), [pr])
        self.assertEqual(src.pulls("f" * 40, title), [])
        pr["base"].pop("repo")
        self.assertEqual(src.pulls(pr["merge_commit_sha"], title), [])

    def test_net_diff_and_reverts(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            def g(*args):
                return git(*args, repo=root)
            g("init", "-q")
            g("config", "user.email", "example@example.invalid")
            g("config", "user.name", "fixture")
            g("config", "commit.gpgSign", "false")
            def add(name):
                write(root / name, name)
                g("add", name)
                g("commit", "-qm", "feat: fixture")
            add("first")
            g("tag", "v1.0.0")
            add("pkg/added")
            def scope():
                return collect("v1.0.0", "HEAD", "v1.0.0", "v1.1.0", Sources({}), root)
            self.assertTrue(scope()["gaps"][0].startswith("UNLINKED:"))
            g("revert", "--no-edit", "HEAD")
            self.assertFalse(scope()["changes"])
            self.assertEqual(len(scope()["withdrawn"]), 1)
            g("revert", "--no-edit", "HEAD")
            self.assertEqual(scope()["paths"], ["pkg/added"])
            self.assertEqual(len(scope()["changes"]), 1)

    def test_review_criteria_and_changed_body(self):
        bindings = read(ROOT / "scripts/release/policy/bindings.json")
        for issue, count in [("423", 9), ("424", 4), ("431", 4)]:
            self.assertEqual(len(bindings[issue]), count)
            self.assertTrue(all(row.get("phase", "deploy") == "deploy" for row in bindings[issue].values()))
            fragment, = (ROOT / "docs/releases/pending").glob(issue + "-*.md")
            self.assertEqual(validate_fragment(block(fragment.read_text()))["issues"], [int(issue)])

        # 真实 Git 净变更配合离线 Issue 材料，正文改动后一律重新映射。
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            git("init", "-q", repo=repo)
            git("config", "user.name", "test", repo=repo)
            git("config", "user.email", "test@example.invalid", repo=repo)
            git("config", "commit.gpgSign", "false", repo=repo)
            git("commit", "--allow-empty", "-qm", "baseline", repo=repo)
            git("tag", "v1.0.0", repo=repo)
            fragment, = (ROOT / "docs/releases/pending").glob("431-*.md")
            paths = [fragment.relative_to(ROOT), *block(fragment.read_text())["contracts"]]
            for name in paths:
                write(repo / name, (ROOT / name).read_text())
            git("add", "docs", repo=repo)
            git("commit", "-qm", "fix: workflow review", repo=repo)
            item = {"body": "### 验收标准\n- [ ] 分别验证工作流权限、事件触发、模型设置、审查内容和去重等原始要求。"
                            "对只能在 main 上进行的实测标明未验证范围，记录可复核的后续验证步骤。"}
            def gather():
                return collect("v1.0.0", "HEAD", "v1.0.0", "v1.1.0", Sources({"issues/431": item}), repo)
            original = gather()
            self.assertEqual(original["gaps"], [])
            self.assertIn("issue_review", original["requirements"][0]["cases"])
            item["body"] += "另有未审核要求。"
            changed = gather()
            self.assertEqual(changed["requirements"][0]["cases"], [])
            _, identity, meta = sample()
            identity.update(previous="v1.0.0", version="v1.1.0", sha=changed["sha"])
            meta["sha"] = changed["sha"]
            frozen = plan(changed, identity, meta)
            result = report(changed, frozen, complete(frozen))
            self.assertEqual(result["requirements"][0]["reason"], "UNMAPPED")
            self.assertIn("431/1", result["gates"]["deploy"]["blocking"])

    def test_progress(self):
        sprints = validate()
        data = read(SNAPSHOT)
        rows = {r["issue"]: r for r in project(data, sprints, events())}
        self.assertIn("v0.10.1", rows[315]["versions"])
        self.assertIn("独立操作", rows[316]["delivery"])
        self.assertIn("无法核对草稿", render(dict(data, visible=False), sprints, []))
        self.assertIn("S-2026-312", rows[314]["sprints"])
        self.assertEqual(render(data, sprints, []), render(data, sprints, []))

    def test_draft_supplement(self):
        scope, _, _ = sample()
        body = notes(scope) + "\n人工补录"
        draft = dict(tag_name=scope["version"], body=body, draft=True, target_commitish=scope["sha"])
        with patch.object(wf, "api", return_value=[draft]):
            self.assertEqual(wf.draft(scope)["body"], body)
            draft["target_commitish"] = "f" * 40
            with self.assertRaises(ValueError):
                wf.draft(scope)

    def test_delivery_content(self):
        scope, _, _ = sample()
        frag = validate_fragment(block((ROOT / "docs/releases/pending/389-workflow.md").read_text()))
        scope["fragments"][frag["id"]] = frag
        scope["changes"]["389"] = {"issue": 389, "fragments": [frag["id"]], "sprints": ["S-2026-389"],
                                   "prs": [400], "prior_ops": []}
        body = notes(scope)
        self.assertEqual(notes(decode(canonical(scope))), body)
        for text in ("#389", "S-2026-389", "PR #400", "配置", "回退", "已知限制", "验收", "manifest.json", "acceptance.md"):
            self.assertIn(text, body)
        with self.assertRaises(ValueError):
            validate_fragment(dict(frag, contracts=["../config.yaml"]))

    def test_reversed_activation(self):
        data = read(SNAPSHOT)
        data["live_sha"] = data["versions"]["v0.10.1"]
        event = dict(environment="production", issue=315, scope="试点账号", state="试点", sha=data["live_sha"],
                     observed_at="2026-12-01T00:00:00Z", evidence=URL + "/issues/315")
        def state(events):
            return next(r["activation"] for r in project(data, validate(), events) if r["issue"] == 315)
        self.assertIn("试点", state([event]))
        self.assertEqual("待复核", state([event, dict(event, observed_at="2026-12-02T00:00:00Z", state="撤销")]))
        self.assertEqual("待复核", state([dict(event, sha="0" * 40)]))

    def test_operation_idempotence(self):
        _, _, meta = sample()
        item = dict(version="v1.0.0", kind="rollback", result="success")
        remote = []
        def fake(path, pages=False, body=None):
            if body:
                remote.append(dict(body, user={"login": "github-actions[bot]"}))
            return remote
        with patch.object(wf, "api", side_effect=fake):
            wf.append_once(meta, item)
            wf.append_once(meta, item)
            self.assertEqual(len(remote), 1)
            with self.assertRaises(ValueError):
                wf.append_once(meta, dict(item, kind="redeploy"))

    def test_iac_handoff_and_candidate_gates(self):
        """双基线和 IaC 交接必须来自 changes，避免工作流合并时把预检挂到归档作业。"""
        text = (ROOT / ".github/workflows/release.yml").read_text()
        changes, rest = text.split("\n  changes:\n", 1)[1].split("\n  collect:\n", 1)
        for key in ("base", "product_base"):
            self.assertIn(key + ": ${{ steps.plan.outputs." + key + " }}", changes)
        for key in ("iac_sha", "iac_identity"):
            self.assertIn(key + ": ${{ steps.iac.outputs." + key + " }}", changes)
        self.assertIn("python3 deploy/iac/toolchain.py --handoff", changes)
        self.assertIn("name: iac-handoff", changes)
        self.assertNotIn("deploy/iac/toolchain.py", rest)
        self.assertIn("needs: changes", rest.split("    steps:", 1)[0])
        for name in ("infra", "migrate", "deploy"):
            job = re.split(r"\n  [a-z-]+:\n", rest.split("\n  " + name + ":\n", 1)[1], maxsplit=1)[0]
            self.assertIn("needs.collect.result == 'success'", job)
            self.assertIn("iac-sha: ${{ needs.changes.outputs.iac_sha }}", job)
            self.assertIn("iac-identity: ${{ needs.changes.outputs.iac_identity }}", job)

    def test_release_workflow(self):
        text = (ROOT / ".github/workflows/release.yml").read_text()
        for name in ("infra", "migrate", "deploy"):
            job = text.split("\n  " + name + ":\n")[1].split("runs-on:")[0]
            self.assertIn("needs.archive-candidate.result == 'success'", job)
            self.assertIn("needs.verify-acceptance.outputs.allow == 'true'", job)
        self.assertIn("inputs.rollback == true", text)
        self.assertIn("environment: product-acceptance", text)
        self.assertIn("needs.pages.result == 'failure'", text)
        self.assertIn("needs.accept.result != 'success'", text)
        exercise = text.split("\n  exercise:")[1].split("\n  verify-acceptance:")[0]
        self.assertNotIn("production", exercise)
        self.assertNotIn("secrets.", exercise)
        self.assertNotIn("write", exercise)
        self.assertNotIn("gh release edit", text)


class Publication(unittest.TestCase):
    def test_full_rehearsal(self):
        """运行真实 check / archive / final。只替换网络和镜像服务。"""
        s, ident, m = sample()
        p = plan(s, ident, m)
        proof = complete(p)[:-2]
        body = notes(s) + "\n人工补充不能丢失"
        rel = dict(id=22, tag_name=s["version"], draft=True, target_commitish=s["sha"], body=body, assets=[])
        rel["assets"].append(dict(name="pages.tar", state="uploaded", digest="sha256:" + ident["pages_sha256"]))
        store = {"candidate.json": canonical(ident).encode()}
        requests = []

        def fake_api(path, **args):
            if path.startswith("releases?"):
                return [rel]
            if path == "releases/22":
                self.assertEqual(args, {"body": {"draft": False, "make_latest": "true"}, "method": "PATCH"})
                requests.append(path)
                rel["draft"] = False
                raise ValueError("模拟发布响应丢失")
            if path == "releases/latest":
                return rel
            if path.startswith("commits/"):
                return {"sha": s["sha"]}
            self.fail(path)

        def fake_gh(*args):
            self.assertEqual(args[0], "release")
            self.assertEqual(args[2], s["version"])
            if args[1] == "upload":
                f = Path(args[3])
                self.assertNotIn(f.name, store)
                store[f.name] = f.read_bytes()
                rel["assets"].append({"name": f.name, "state": "uploaded", "digest": "sha256:" + digest(store[f.name])})
            elif args[1] == "download":
                (Path(args[6]) / args[4]).write_bytes(store[args[4]])
            else:
                self.fail(args[1])

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            env = dict(SCOPE_HASH=fingerprint(s), PROOF_HASH=fingerprint(proof), PREV=s["previous"], NEXT=s["version"],
                       APP="true", WEB="false", DIGEST=ident["image_digest"], PAGES_HASH=ident["pages_sha256"],
                       GITHUB_STEP_SUMMARY=str(root / "summary"), GITHUB_OUTPUT=str(root / "output"), PUBLISHED="false",
                       LIVE_IMAGE="ghcr.io/l0sgai/qubar@" + ident["image_digest"], PLAN_ID=p["plan_id"], DEPLOY_ATTEMPT="1",
                       SMOKE_ATTEMPT="1", ACCEPT_ATTEMPT="1", APPROVAL_HASH="abc", BODY_HASH=digest(body))
            write(root / "delivery.json", s)
            write(root / "manifest.json", {"sha": s["previous_sha"], "image": "previous@" + ident["previous_image"],
                                           "pages": {"sha256": ident["previous_pages"]}})
            write(root / "plan.json", p)
            write(root / "proof.json", proof)
            write(root / "final-manifest.json", {"sha": s["sha"]})
            with patch.dict(wf.ENV, env, clear=True), patch.object(wf, "api", side_effect=fake_api), \
                    patch.object(wf, "github", side_effect=fake_gh), patch.object(wf, "docker") as docker, \
                    patch.object(wf, "formal", return_value=s["previous_sha"]), patch.object(wf, "approval", return_value="abc"), \
                    patch.object(wf, "collect", return_value=s):
                wf.check(root, m)
                result = read(root / "acceptance.json")
                self.assertFalse(result["gates"]["publish"]["allow"])
                wf.ENV["REPORT_HASH"] = fingerprint(result)
                wf.archive(root, m)
                wf.archive(root, m)
                self.assertEqual(len(store), 5)
                with patch.dict(wf.ENV, DEPLOY_ATTEMPT="2"), self.assertRaises(ValueError):
                    wf.final(root, m)
                with patch.dict(wf.ENV, LIVE_IMAGE="wrong"), self.assertRaises(ValueError):
                    wf.final(root, m)
                with patch.dict(wf.ENV, APPROVAL_HASH="stale"), self.assertRaises(ValueError):
                    wf.final(root, m)
                with patch.dict(wf.ENV, BODY_HASH="edited"), self.assertRaises(ValueError):
                    wf.final(root, m)
                self.assertTrue(rel["draft"])
                self.assertFalse(requests)
                wf.final(root, m)
                self.assertEqual(requests, ["releases/22"])
                self.assertEqual(rel["body"], body)
                self.assertTrue(decode(store["acceptance.json"])["gates"]["publish"]["allow"])
                for name, sha in decode(store["manifest.json"])["acceptance"].items():
                    self.assertEqual(digest(store[name]), sha)
                docker.assert_called_once()

    def test_typed_operation_records(self):
        _, _, m = sample()
        for kind, options, inputs in (
                ("infra", {"infra": "true"}, {}), ("db", {"db": "true"}, {}),
                ("infra+config", {"infra": "true"}, {"CONFIG_CHANGE": "true"}),
                ("rollback", {}, {"ROLLBACK": "true"}), ("redeploy", {"published": "true"}, {})):
            jobs = {n: dict(result="success", outputs={}) for n in
                    ("changes", "deploy", "accept", "github-release", "stage", "verify-acceptance", "recover-pages")}
            jobs["changes"]["outputs"] = dict(options, product_base="v0.10.1")
            for result in ("success", "failure", "cancelled"):
                jobs["deploy"]["result"] = result
                with tempfile.TemporaryDirectory() as tmp, patch.dict(wf.ENV, dict(inputs, JOBS=canonical(jobs)), clear=True), \
                        patch.object(wf, "api", return_value={"run_started_at": "2026-01-15T00:00:00Z"}), \
                        patch.object(wf, "summary"), patch.object(wf, "append_once") as log:
                    wf.audit(Path(tmp), m)
                    item = log.call_args.args[1]
                    self.assertEqual(item["kind"], kind)
                    self.assertEqual(item["result"] == "success", result == "success")
                    self.assertEqual(item["version"], "v0.10.1")

    def test_materials_ignore_timestamp_only_changes(self):
        scope, _, _ = sample()
        source = scope["sources"]["issue/1"]
        source.update(updated_at="2026-12-28", sha256=digest("原要求"))
        before = wf.material_hash(scope)
        source["updated_at"] = "2026-12-29"
        self.assertEqual(before, wf.material_hash(scope))
        source["sha256"] = digest("新要求")
        self.assertNotEqual(before, wf.material_hash(scope))

    def test_missing_artifacts_still_report(self):
        scope, _, meta = sample()
        with tempfile.TemporaryDirectory() as tmp, patch.object(wf, "summary"), patch.dict(
                wf.ENV, NEXT="v1.0.1", PREV="v1.0.0", SCOPE_HASH=fingerprint(scope)):
            folder = Path(tmp)
            for count in (0, 1):
                wf.incomplete(folder, meta)
                data = read(folder / "incomplete/report.json")
                self.assertFalse(any(gate["allow"] for gate in data["gates"].values()))
                self.assertEqual(len(data["requirements"]), count)
                self.assertEqual(data["result"], "UNVERIFIED")
                self.assertNotIn("plan_id", data)
                self.assertTrue((folder / "incomplete/report.md").is_file())
                write(folder / "delivery.json", scope)

    def test_foreign_run_rejected(self):
        with patch.dict(wf.ENV, {"GITHUB_REPOSITORY": "other/repo"}, clear=True), self.assertRaises(ValueError):
            wf.run_meta()

    def test_unmatched_draft(self):
        scope, _, _ = sample()
        with patch.object(wf, "api", return_value=[]), self.assertRaises(ValueError):
            wf.draft(scope)


if __name__ == "__main__":
    unittest.main()
