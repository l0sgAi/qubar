"""计算本次 CI 需要执行的任务。无法证明可以省略时执行全量。"""

import json
import os
import re
import subprocess
from pathlib import Path

ALL = {"go", "integration", "web", "image", "db", "iac"}


def classify(paths):
    required = set()
    if not paths:
        return ALL
    for path in paths:
        if path.startswith("web/"):
            required.add("web")
        elif path.startswith(("docs/api/", "docs/pgsql-ddl/")) or (
                path.startswith("docs/") and "frontend" in path.lower()):
            required.update({"go", "integration", "web"})
        elif (path.startswith("docs/") and path.endswith(".md")) or path in {
                "LICENSE", "README.md", "README.zh-CN.md", "CONTRIBUTING.md", "CONTRIBUTING.zh-CN.md"}:
            continue
        elif path.startswith(("pkg/", "cmd/")):
            required.update({"go", "integration", "image"})
            # 对外结构也可能定义在领域层，保留生产 Go 代码的跨端检查。
            if not path.endswith("_test.go"):
                required.add("web")
        elif path.startswith("migrations/"):
            required.update({"db", "integration"})
        elif path in {"Dockerfile", ".dockerignore"}:
            required.add("image")
        elif path.startswith(("deploy/terraform/", "deploy/scripts/")):
            required.add("iac")
        elif path.startswith("deploy/ansible/"):
            required.update({"iac", "db"})
        else:
            return ALL
    return required


def git(*args):
    return subprocess.check_output(["git", *args], encoding="utf-8").rstrip("\n")


def api(path):
    repo = os.environ["GITHUB_REPOSITORY"]
    return json.loads(subprocess.check_output(["gh", "api", f"repos/{repo}/{path}"], timeout=15))


def verified_merge(before, sha):
    # 只复用以最新 develop 为父基线、内容与已测 head 完全相同的普通合并。
    parents = git("show", "-s", "--format=%P", sha).split()
    if len(parents) != 2 or parents[0] != before:
        return False
    head = parents[1]
    if git("merge-base", before, head) != before or git("rev-parse", sha + "^{tree}") != git("rev-parse", head + "^{tree}"):
        return False
    repo = os.environ["GITHUB_REPOSITORY"]
    if not any(pr["merged_at"] and pr["merge_commit_sha"] == sha and pr["base"]["ref"] == "develop"
               and pr["head"]["sha"] == head and (pr["head"]["repo"] or {}).get("full_name") == repo
               for pr in api(f"commits/{sha}/pulls")):
        return False
    runs = api(f"actions/workflows/ci.yml/runs?head_sha={head}&per_page=1")["workflow_runs"]
    return bool(runs and runs[0]["head_sha"] == head and runs[0]["event"] in {"pull_request", "workflow_dispatch"}
                and runs[0]["conclusion"] == "success")


def scope(event, payload, sha):
    if event == "push" and not payload.get("forced", True) and payload["ref"] == "refs/heads/develop":
        if verified_merge(payload["before"], sha):
            return set()
    if event == "pull_request" and payload["pull_request"]["base"]["ref"] == "develop":
        base = payload["pull_request"]["base"]["sha"]
    elif event == "workflow_dispatch" and (payload.get("inputs") or {}).get("pr"):
        number = payload["inputs"]["pr"]
        if not re.fullmatch(r"[1-9][0-9]*", number):
            return ALL
        pr = api(f"pulls/{number}")
        if (pr["state"] != "open" or pr["base"]["ref"] != "develop" or pr["head"]["sha"] != sha
                or pr["head"]["repo"]["full_name"] != os.environ["GITHUB_REPOSITORY"]):
            return ALL
        base = pr["base"]["sha"]
    else:
        return ALL
    if not re.fullmatch("[a-f0-9]{40}", base) or git("merge-base", base, sha) != base:
        return ALL
    # 禁用重命名检测，跨目录移动同时覆盖原路径与新路径。
    paths = git("diff", "--no-renames", "--name-only", "-z", base, sha, "--").rstrip("\0")
    return classify(paths.split("\0"))


if __name__ == "__main__":
    try:
        required = scope(os.environ["GITHUB_EVENT_NAME"], json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text()),
                         os.environ["GITHUB_SHA"])
    except (OSError, ValueError, KeyError, TypeError, subprocess.SubprocessError) as exc:
        print(f"无法核实变更范围，执行全量检查（{type(exc).__name__}）")
        required = ALL
    print("本次检查", sorted(required))
    with open(os.environ["GITHUB_OUTPUT"], "a") as out:
        for job in sorted(ALL):
            print(f"{job}={str(job in required).lower()}", file=out)
