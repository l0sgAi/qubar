"""验证 CI 范围计算、合入证据和必需检查汇总。"""

import os
import subprocess
import unittest
from pathlib import Path
from unittest.mock import patch

import ci_scope as ci

BASE, HEAD, MERGE = "a" * 40, "b" * 40, "c" * 40
REPO = "example/project"
PR = {"head": {"sha": HEAD, "repo": {"full_name": REPO}}, "state": "open",
      "base": {"sha": BASE, "ref": "develop"}}


@patch.dict(os.environ, GITHUB_REPOSITORY=REPO)
class ScopeTest(unittest.TestCase):
    def test_paths(self):
        for paths, expected in [
            (["docs/guide.md"], set()), (["web/a.js"], {"web"}),
            (["pkg/a.go"], {"web", "go", "integration", "image"}),
            (["cmd/a_test.go"], {"go", "integration", "image"}),
            (["docs/api/spec.md"], {"web", "go", "integration"}),
            (["migrations/a.sql", "deploy/scripts/a.sh"], {"db", "integration", "iac"}),
            (["deploy/ansible/test"], {"db", "iac"}), (["Dockerfile"], {"image"}),
            ([".github/workflows/ci.yml"], ci.ALL), (["Makefile"], ci.ALL),
            (["go.mod"], ci.ALL), (["docs/guide.md", "novel"], ci.ALL), ([], ci.ALL),
        ]:
            with self.subTest(paths=paths):
                self.assertEqual(ci.classify(paths), expected)

    def test_pr_and_sync(self):
        with patch.object(ci, "api", return_value=PR), patch.object(ci, "git", side_effect=[BASE, "web/a\0"] * 2):
            self.assertEqual(ci.scope("pull_request", {"pull_request": PR}, MERGE), {"web"})
            self.assertEqual(ci.scope("workflow_dispatch", {"inputs": {"pr": "42"}}, HEAD), {"web"})
            self.assertEqual(ci.scope("workflow_dispatch", {"inputs": {"pr": "42"}}, MERGE), ci.ALL)
        with patch.object(ci, "git", return_value=HEAD):
            self.assertEqual(ci.scope("pull_request", {"pull_request": PR}, MERGE), ci.ALL)
        self.assertEqual(ci.scope("pull_request", {"pull_request": {"base": {"ref": "main"}}}, MERGE), ci.ALL)
        self.assertEqual(ci.scope("workflow_dispatch", {}, HEAD), ci.ALL)

    def test_nightly_dispatch_without_inputs_is_full(self):
        for inputs in (None, {}, {"pr": ""}):
            self.assertEqual(ci.scope("workflow_dispatch", {"inputs": inputs}, HEAD), ci.ALL)

    def test_only_verified_merge_is_light(self):
        event = dict(ref="refs/heads/develop", forced=False, before=BASE)
        merged = dict(PR, merged_at="now", merge_commit_sha=MERGE)
        run = dict(head_sha=HEAD, event="pull_request", conclusion="success")
        for tree, pr, job, expected in [
            ("same", merged, run, set()), ("other", merged, run, ci.ALL),
            ("same", dict(merged, merged_at=None), run, ci.ALL),
            ("same", merged, dict(run, head_sha=BASE), ci.ALL),
            ("same", merged, dict(run, conclusion="failure"), ci.ALL),
        ]:
            with patch.object(ci, "git", side_effect=[BASE + " " + HEAD, BASE, "same", tree]), \
                    patch.object(ci, "api", side_effect=[[pr], {"workflow_runs": [job]}]):
                self.assertEqual(ci.scope("push", event, MERGE), expected)
        self.assertEqual(ci.scope("push", dict(event, forced=True), MERGE), ci.ALL)
        with patch.object(ci, "git", return_value=BASE):
            self.assertEqual(ci.scope("push", event, MERGE), ci.ALL)

    def test_required_checks_cannot_silently_skip(self):
        text = (Path(__file__).resolve().parents[1] / ".github/workflows/ci.yml").read_text()
        script = text.split('          test "$SCOPE"', 1)[1]
        for scope, required, result, lint, ok in [
            ("success", "true", "success", "success", True), ("success", "false", "skipped", "skipped", True),
            ("failure", "false", "skipped", "skipped", False), ("success", "", "skipped", "skipped", False),
            ("success", "true", "skipped", "success", False), ("success", "true", "failure", "success", False),
            ("success", "true", "success", "cancelled", False), ("success", "false", "success", "skipped", False),
        ]:
            env = dict(os.environ, SCOPE=scope, REQUIRED=required, RESULT=result, LINT=lint, CHECK="go")
            code = subprocess.run(["bash", "-ec", 'test "$SCOPE"' + script], env=env).returncode
            self.assertEqual(code == 0, ok)


if __name__ == "__main__":
    unittest.main()
