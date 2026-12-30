"""受审的整套命令。仅返回计数和脱敏摘要，外部内容不得提供命令或参数。"""
import json
import os
import re
import shlex
import subprocess
import sys

from common import HERE, ROOT, digest

PY = [sys.executable, "-B"]
SUITES = {
    "verify": [["make", "verify", f"BIN={ROOT / 'bin'}"]],
    "version": [[*PY, "scripts/test-product-release.py"], ["bash", "scripts/test-stage-product.sh"]],
    "history": [[*PY, "scripts/release/check_history.py"]],
    "go_toolchain": [[*PY, "scripts/release/check_contracts.py", "GoToolchain"]],
    "markdown_module": [[*PY, "scripts/release/check_contracts.py", "MarkdownModule"]],
    "reply_docs": [[*PY, "scripts/release/check_contracts.py", "ReplyDocs"]],
    "review_contracts": [[*PY, "scripts/test-review-contracts.py"]],
    "issue_review": [["node", "--test", "--test-reporter=tap", "scripts/test-issue-review.cjs"]],
    "iac": [[*PY, "deploy/iac/test_toolchain.py"], [*PY, "scripts/release/check_contracts.py", "IaC"]],
    "agent": [[*PY, "scripts/test-agent-workflow.py"], [*PY, "scripts/test-ci-scope.py"],
              ["node", "--test", "--test-reporter=tap", "scripts/test-agent-gate.cjs", "scripts/test-claude-review.cjs"],
              [*PY, "scripts/release/check_contracts.py", "Agent"]],
}


def clean_env():
    return {k: os.environ[k] for k in ("HOME", "PATH", "TMPDIR", "GOPATH", "GOCACHE", "DOCKER_HOST", "LANG")
            if k in os.environ}


def suite(repo, key):
    logs = []
    for command in SUITES[key]:
        proc = subprocess.run(command, cwd=repo, env=clean_env(), capture_output=True, timeout=1200)
        log = proc.stdout + proc.stderr
        logs.append(log)
        if proc.returncode:
            return "ASSERTION", {}
        if re.search(rb"skipped=[1-9]|^# (?:skipped|todo) [1-9]|--- SKIP", log, re.M):
            return "SKIPPED", {}
        if command[0] == sys.executable and key != "version" and not re.search(rb"Ran [1-9]\d* tests? in ", log):
            return "NO_MATCH", {}
        if command[0] == "node" and not re.search(rb"^# pass [1-9]", log, re.M):
            return "NO_MATCH", {}
        if key == "verify" and (b"verify ok" not in log or b"migrate-test ok" not in log):
            return "MISSING_RECEIPT", {}
    return "OK", {"commands": len(logs), "output_sha256": digest(b"\n".join(logs))}


def integration(repo, lab, arch, cases, record):
    # 与 make test-integration 相同的标签和包集合，每个测试进程只连接本轮回环空间。
    env = dict(clean_env(), CGO_ENABLED="0", GOOS="linux", GOARCH=arch, QUBAR_LAB=lab.name,
               QUBAR_LAB_CONFIG=str(lab.work / "config.yaml"), QUBAR_LAB_REPO=str(repo))
    command = ["go", "test", "-tags", "integration", "-count=1", "-json", "-p", "2",
               "-exec", shlex.join([sys.executable, "-B", str(HERE / "go_exec.py")]), "./pkg/..."]
    proc = subprocess.run(command, cwd=repo, env=env, capture_output=True, timeout=1200)
    events = [json.loads(line) for line in proc.stdout.splitlines()]
    for key, spec in cases.items():
        if len(spec) != 4:
            continue
        package, test = "interestBar/pkg/" + spec[2], spec[3]
        matched = [row for row in events if row.get("Package") == package and
                   (row.get("Test") == test or row.get("Test", "").startswith(test + "/"))]
        actions = [row["Action"] for row in matched if row["Test"] == test]
        if not matched:
            record(key, {}, "NO_MATCH")
        elif any(row["Action"] == "skip" for row in matched):
            record(key, {}, "SKIPPED")
        elif actions.count("run") == actions.count("pass") == 1 and not any(row["Action"] == "fail" for row in matched):
            record(key, {"test": test, "exit": 0, "pass": True, "events": len(matched),
                         "events_sha256": digest(json.dumps(matched, sort_keys=True))})
        else:
            record(key, {}, "ASSERTION")
    if proc.returncode or any(row["Action"] == "fail" for row in events):
        print("集成测试失败包", sorted({row.get("Package", "") for row in events if row["Action"] == "fail"}), flush=True)
        return "ASSERTION", {}
    # 没有测试文件的包在 go test -json 中也会有包级 skip。
    tests = [row for row in events if row.get("Test")]
    if any(row["Action"] == "skip" for row in tests):
        return "SKIPPED", {}
    passed = sum(row["Action"] == "pass" for row in tests)
    if not passed or passed != sum(row["Action"] == "run" for row in tests):
        return "NO_MATCH", {}
    return "OK", {"passed": passed, "skipped": 0, "events_sha256": digest(proc.stdout)}
