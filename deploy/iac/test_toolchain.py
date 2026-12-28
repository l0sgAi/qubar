"""普通 PR 可运行的故障注入，无真实凭据和部署权限。"""
import contextlib
import io
import json
import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import build
import release
import toolchain as tc


def example(**changes):
    return dict({
        "mode": "release", "version": "v1.0.0", "revision": "d" * 40,
        "digest": "sha256:" + "a" * 64, "identity": "c" * 64,
        "r2": "https://iac.invalid", "archive_sha256": "b" * 64,
        "test_sha256": "e" * 64, "scan_sha256": "f" * 64, "locks": tc.locks(),
    }, **changes)


class Tests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.work = Path(temp.name)

    def test_offline_inputs(self):
        build.inputs(self.work)
        for lock in ("wheels.sha256", "posix.sha256"):
            with self.subTest(lock=lock):
                file = next(build.verified(lock, build.OFFLINE))
                for state in ("missing", "corrupt"):
                    if state == "corrupt":
                        (self.work / file.name).write_bytes(b"damaged")
                    with self.assertRaisesRegex(ValueError, file.name):
                        list(build.verified(lock, self.work))

    def test_invalid_version_digest_and_lock(self):
        for data in [example(version="latest"), example(digest="latest"), example(locks={}),
                     example(mode="bootstrap"), example(r2="http://untrusted.invalid")]:
            with self.assertRaises(ValueError), patch.object(tc, "pull") as pull:
                tc.acquire(data)
            pull.assert_not_called()

    @patch.object(tc, "verify_labels")
    def test_primary_requires_pinned_identity(self, verify):
        data = example()
        with patch.object(tc, "pull", return_value=True) as pull, \
                patch.object(tc, "inspect", return_value=("id", data["identity"])) as inspect, \
                patch.object(tc, "fetch_backup") as backup:
            self.assertEqual(tc.acquire(data), ("id", "ghcr"))
            pull.assert_called_once_with(tc.REPO + "@" + data["digest"])
            verify.assert_called_once_with("id", data)
            inspect.return_value = "id", "wrong"
            with self.assertRaises(ValueError):
                tc.acquire(data)
            backup.assert_not_called()

    def test_unavailable_and_integrity_errors_are_distinct(self):
        with patch.object(subprocess, "run") as run:
            run.return_value = subprocess.CompletedProcess([], 1, stderr="503 Service Unavailable")
            self.assertFalse(tc.pull("ref"))
            for error in ["503 digest mismatch", "certificate verify failed", "unexpected failure"]:
                run.return_value = subprocess.CompletedProcess([], 1, stderr=error)
                with self.assertRaises(ValueError):
                    tc.pull("ref")

    def test_missing_or_corrupt_backup_never_loaded(self):
        for error in (FileNotFoundError(), None):
            with patch.object(tc, "pull", return_value=False), patch.object(tc, "docker") as docker, \
                    patch.object(tc, "fetch_backup", side_effect=error or
                                 (lambda data, path: path.write_bytes(b"corrupt"))):
                with self.assertRaises((FileNotFoundError, ValueError)):
                    tc.acquire(example())
                docker.assert_not_called()

    def test_mirror_cannot_replace_manifest(self):
        data = example()
        with patch.object(tc, "download", side_effect=lambda url, path:
                          path.write_text(json.dumps(example(digest="sha256:" + "d" * 64)))) as get:
            with self.assertRaisesRegex(ValueError, "R2 清单"):
                tc.fetch_backup(data, self.work / tc.ARCHIVE)
            self.assertEqual(get.call_count, 1)

    def test_bad_loaded_identity(self):
        path = self.work / "bad"
        path.write_bytes(b"x")
        with patch.object(tc, "docker", return_value="Loaded image: qubar-iac-archive:expected"), \
                patch.object(tc, "inspect", return_value=("id", "different")):
            with self.assertRaisesRegex(ValueError, "身份"):
                tc.restore(path, tc.sha(path), "expected")

    def test_failed_preflight_never_hands_off_or_deploys(self):
        for step in ("acquire", "offline", "handoff"):
            output = self.work / step
            with patch.dict(os.environ, GITHUB_OUTPUT=str(output)), \
                    patch.object(tc, "acquire", return_value=("id", "r2")) as acquire, \
                    patch.object(tc, "inspect", return_value=("id", "identity")), \
                    patch.object(tc, "check") as check, patch.object(tc, "save") as save, \
                    contextlib.redirect_stdout(io.StringIO()):
                {"acquire": acquire, "offline": check, "handoff": save}[step].side_effect = ValueError("failure")
                with self.assertRaises(ValueError):
                    tc.preflight(example(), self.work, handoff=True)
            report = json.loads((self.work / "preflight.json").read_text())
            self.assertEqual((report["result"], report["step"]), ("FAIL", step))
            self.assertFalse(output.exists())

    def test_workflow_boundaries(self):
        workflows = tc.ROOT / ".github/workflows"
        ci = (workflows / "ci.yml").read_text().split("  run-iac:\n")[1].split("  run-web:")[0]
        prod = (workflows / "release.yml").read_text()
        access = (tc.ROOT / ".github/actions/prod-access/action.yml").read_text()
        publish = (workflows / "iac-toolchain.yml").read_text()
        for text in (ci, prod.split("  web-build:")[0]):
            self.assertIn("python3 deploy/iac/toolchain.py", text)
        for text in (ci, prod, access):
            for forbidden in ("pip install", "ansible-galaxy collection install", "setup-terraform"):
                self.assertNotIn(forbidden, text)
        for job in ("build", "stage", "infra", "migrate", "deploy"):
            section = prod.split(f"\n  {job}:\n")[1].split("    steps:")[0]
            self.assertIn("needs: [changes,", section)
        self.assertEqual(prod.count("iac-sha: ${{ needs.changes.outputs.iac_sha }}"), 3)
        self.assertLess(access.index("python3 deploy/iac/handoff.py"), access.index("terraform apply -auto-approve"))
        self.assertLess(access.index("cloudflared --version"), access.index("terraform apply -auto-approve"))
        self.assertNotIn("secrets.", ci)
        self.assertNotIn("pull_request", publish)
        self.assertNotIn("packages: write", publish)
        self.assertIn("environment: iac-publish", publish)
        self.assertNotIn("secrets.", publish.split("\n  publish:")[0])
        self.assertNotIn("secrets.R2_", publish)

    def test_publish_forbidden_for_pr(self):
        with patch.dict(os.environ, GITHUB_EVENT_NAME="pull_request", GITHUB_REPOSITORY="l0sgAi/qubar",
                        GITHUB_REF="refs/heads/main"), patch.object(release, "upload") as upload:
            with self.assertRaisesRegex(ValueError, "main"):
                release.publish(self.work, "v1.0.0")
            upload.assert_not_called()


if __name__ == "__main__":
    unittest.main(verbosity=2)
