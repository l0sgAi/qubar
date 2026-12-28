"""离线验证本地 agent 的开工与合并边界，所有 gh 调用均使用测试数据。"""

import importlib.util
import json
import unittest
from pathlib import Path
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("workflow", Path(__file__).with_name("agent-workflow.py"))
workflow = importlib.util.module_from_spec(spec)
spec.loader.exec_module(workflow)

REPO = "l0sgAi/qubar"
HEAD = "abcdef01" * 5
REQUIRED = "go db image iac gitleaks integration web risk-gate claude-review".split()


class WorkflowTest(unittest.TestCase):
    def setUp(self):
        self.issue = {"state": "open", "labels": [{"name": "enhancement"}, {"name": "agent:triage"}]}
        self.pr = dict(body="Closes #42", state="OPEN", isDraft=False, isCrossRepository=False, baseRefName="develop",
                       baseRefOid="1" * 40, headRefOid=HEAD, mergeable="MERGEABLE", mergeStateStatus="CLEAN",
                       labels=[{"name": "risk:high"}], autoMergeRequest=None, reviewDecision="")
        self.checks = {name: dict(name=name, state="SUCCESS", description="") for name in REQUIRED}
        self.checks["risk-gate"]["description"] = "risk:high approved by alice at abcdef0"
        self.checks["claude-review"]["description"] = "no blocking issues · req=pass impl=pass sys=pass"
        self.comment = {"user": {"login": "alice", "type": "User"}, "body": "/approve abcdef0"}
        self.permission = "write"
        self.views = 0
        self.changed = {}
        self.writes = []
        # 不输出模拟的“已合入”消息，以免被误当作真实操作结果。
        for mock in (patch.object(workflow, "gh", side_effect=self.github), patch("builtins.print")):
            mock.start()
            self.addCleanup(mock.stop)

    def github(self, *args):
        if args == ("api", f"repos/{REPO}/issues/42"):
            return self.issue
        if args[:2] == ("api", f"repos/{REPO}/actions/runs/123"):
            return self.run_record
        if args[:2] == ("pr", "view"):
            self.views += 1
            return {**self.pr, **(self.changed if self.views > 1 else {})}
        if args[:2] == ("pr", "checks"):
            return list(self.checks.values())
        if args[0] == "api" and any(f"repos/{REPO}/issues/42/comments" in a for a in args):
            self.assertIn("--paginate", args)
            self.assertIn("--slurp", args)
            return [[], [self.comment]]
        if args == ("api", f"repos/{REPO}/collaborators/alice/permission"):
            return {"permission": self.permission}
        if args[:2] == ("issue", "close"):
            self.issue["state"] = "closed"
        elif args[:2] in (("workflow", "run"), ("pr", "create")) or "/update-branch" in args[1]:
            pass
        elif args[:2] == ("issue", "edit"):
            self.issue["labels"] = [{"name": "enhancement"}, {"name": args[args.index("--add-label") + 1]}]
        elif args[:2] != ("pr", "merge"):
            self.fail(f"意外的 gh 调用 {args}")
        self.writes.append(args)

    def test_preview_never_writes(self):
        workflow.start(42)
        workflow.merge(42)
        self.assertEqual(self.writes, [])

    def test_ruleset_matches_required_checks(self):
        path = Path(__file__).resolve().parents[1] / ".github/rulesets/develop.json"
        rules = json.loads(path.read_text())["rules"]
        expected = {check["context"] for rule in rules if rule["type"] == "required_status_checks"
                    for check in rule["parameters"]["required_status_checks"]}
        self.assertEqual(workflow.REQUIRED, expected)

    def test_start_routes_only_the_named_issue(self):
        for old, new in [("agent:triage", "agent:local"), ("agent:found", "agent:ready")]:
            with self.subTest(old=old):
                self.issue["labels"][1]["name"] = old
                workflow.start(42, actions=new == "agent:ready", execute=True)
                self.assertEqual(self.writes, [("issue", "edit", "42", "-R", REPO,
                                                "--remove-label", old, "--add-label", new)])
                self.writes.clear()

    def test_start_is_idempotent(self):
        self.issue["labels"] = [{"name": "agent:local"}]
        workflow.start(42, execute=True)
        self.assertEqual(self.writes, [])

    def test_start_rejects_claimed_closed_or_pull_request(self):
        for change in ({"labels": [{"name": "agent:wip"}]}, {"labels": [{"name": "agent:review"}]},
                       {"labels": [{"name": "hold"}]}, {"state": "closed"}, {"pull_request": {"url": "pr"}}):
            with self.subTest(change=change), patch.dict(self.issue, change), self.assertRaises(RuntimeError):
                workflow.start(42, execute=True)
        self.assertEqual(self.writes, [])

    def test_merge_pins_reviewed_head(self):
        workflow.merge(42, execute=True)
        self.assertGreaterEqual(self.views, 2)
        (command,) = self.writes
        self.assertEqual(command[:3], ("pr", "merge", "42"))
        self.assertEqual(command[command.index("-R") + 1], REPO)
        self.assertEqual(command[command.index("--match-head-commit") + 1], HEAD)
        self.assertIn("--merge", command)
        self.assertFalse({"--admin", "--auto"}.intersection(command))

    def reject_merge(self):
        with self.assertRaises(RuntimeError):
            workflow.merge(42, execute=True)
        self.assertEqual(self.writes, [])

    def test_merge_rejects_unsafe_pr(self):
        for change in ({"state": "CLOSED"}, {"isDraft": True}, {"isCrossRepository": True},
                       {"baseRefName": "main"}, {"mergeStateStatus": "BEHIND"}, {"mergeStateStatus": "BLOCKED"},
                       {"reviewDecision": "CHANGES_REQUESTED"}, {"autoMergeRequest": {"enabledBy": "alice"}},
                       {"labels": []}, {"labels": self.pr["labels"] + [{"name": "hold"}]}):
            with self.subTest(change=change), patch.dict(self.pr, change):
                self.reject_merge()

    def test_merge_rechecks_base_and_head_before_write(self):
        for field in ("baseRefOid", "headRefOid"):
            with self.subTest(field=field):
                self.views = 0
                self.changed = {field: "abcdef0" + "f" * 33}
                self.reject_merge()

    def test_merge_requires_every_check(self):
        for name in REQUIRED:
            with self.subTest(missing=name), patch.dict(self.checks):
                del self.checks[name]
                self.reject_merge()
        for name, state in [("go", "FAILURE"), ("claude-review", "PENDING"), ("risk-gate", "PENDING")]:
            with self.subTest(name=name), patch.dict(self.checks[name], state=state):
                self.reject_merge()
        with patch.dict(self.checks, extra=dict(name="new-check", state="PENDING")):
            self.reject_merge()
        for desc in ("dependabot: dependency-only PR", "", None):
            with self.subTest(description=desc), patch.dict(self.checks["claude-review"], description=desc):
                self.reject_merge()

    def test_merge_requires_current_human_approval(self):
        with patch.dict(self.checks["risk-gate"], description="not risk:high"):
            self.reject_merge()
        for change in ({"body": "/approve 1234567"}, {"body": "/approve abcdef"},
                       {"user": {"login": "alice", "type": "Bot"}}, {"user": {"login": "bob", "type": "User"}}):
            with self.subTest(change=change), patch.dict(self.comment, change):
                self.reject_merge()
        self.permission = "read"
        self.reject_merge()


    def test_agent_approval_pins_source_and_head(self):
        self.pr["mergeStateStatus"] = "BLOCKED"
        for sha, source in [(HEAD, ""), (HEAD, "issue:42"), ("b" * 40, "chat:123")]:
            with self.assertRaises(RuntimeError):
                workflow.approve(42, sha, source, True)
        workflow.approve(42, HEAD, "chat:123")
        self.assertFalse(self.writes)
        workflow.approve(42, HEAD, "chat:123", True)
        self.assertEqual(self.writes, [("workflow", "run", "pr-gate.yml", "-R", REPO, "--ref", "main",
                                        "-f", "pr=42", "-f", "agent_sha=" + HEAD, "-f", "source=chat:123")])

    def test_agent_approval_provenance(self):
        self.run_record = dict(display_title=f"Agent PR#42 {HEAD}", path=".github/workflows/pr-gate.yml", head_branch="main", event="workflow_dispatch",
                               conclusion="success", run_attempt=1, actor=dict(login="alice", type="User"),
                               head_repository={"full_name": REPO})
        gate = self.checks["risk-gate"]
        gate.update(description=f"agent PR#42 {HEAD} by alice", link=f"https://github.com/{REPO}/actions/runs/123")
        workflow.merge(42, expected=HEAD)
        for change in [dict(display_title="Risk gate PR#42"), dict(head_branch="develop"), dict(run_attempt=2), dict(conclusion="failure"),
                       dict(actor=dict(login="bob", type="User")), dict(event="push"), dict(path="other.yml")]:
            with patch.dict(self.run_record, change):
                self.reject_merge()
        for change in [dict(link="https://example.org"), dict(description=f"agent PR#43 {HEAD} by alice")]:
            with patch.dict(gate, change):
                self.reject_merge()
        self.permission = "read"
        self.reject_merge()

    def test_sync_and_finish(self):
        with patch.dict(self.pr, mergeStateStatus="BEHIND"):
            workflow.sync(42, True)
        self.assertIn("expected_head_sha=" + HEAD, self.writes.pop())
        with self.assertRaises(RuntimeError):
            workflow.finish(42, 43, HEAD, True)
        with self.assertRaises(RuntimeError):
            workflow.finish(42, 42, "b" * 40, True)
        self.assertFalse(self.writes)
        self.issue["labels"] = [{"name": "agent:review"}]
        self.pr["state"] = "MERGED"
        workflow.finish(42, 42, HEAD, True)
        self.assertEqual(self.issue["state"], "closed")
        self.assertEqual(len(self.writes), 1)
        workflow.finish(42, 42, HEAD, True)
        self.assertEqual(len(self.writes), 1)

    def test_pr_requires_explicit_link_and_local_assignment(self):
        self.assertFalse(workflow.linked("Closes #42\nCloses #43", 42))
        self.assertTrue(workflow.linked("Closes #42\r\n", 42))
        with self.assertRaises(RuntimeError):
            workflow.create_pr(42, "title", "body", True)
        self.issue["labels"] = [{"name": "agent:local"}]
        with patch.object(Path, "read_text", return_value="Closes #42"), \
                patch("subprocess.check_output", return_value="feature/example"):
            workflow.create_pr(42, "title", "body", True)
        self.assertEqual(self.writes[0][:2], ("pr", "create"))
        self.assertEqual(self.writes[1][-1], "agent:review")


if __name__ == "__main__":
    unittest.main()
