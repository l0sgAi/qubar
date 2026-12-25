"""qubar 本地 agent 的开工分流和高风险 PR 合并。默认只读，操作范围由人工指令确定。"""

import argparse
import json
import os
import re
import subprocess
import sys

REPO = "l0sgAi/qubar"
REQUIRED = {"go", "db", "image", "iac", "gitleaks", "integration", "web",
            "risk-gate", "claude-review"}


def gh(*args):
    result = subprocess.run(["gh", *args], capture_output=True, text=True)
    if result.returncode:
        raise RuntimeError(result.stderr.strip() or "GitHub 检查未通过或仍在运行")
    if args[:2] not in (("pr", "merge"), ("issue", "edit")):
        return json.loads(result.stdout)


def labels(item):
    return {label["name"] for label in item["labels"]}


def start(number, actions=False, execute=False):
    """只切换明确下达开发指令的单个 issue，默认由本地会话处理。"""
    issue = gh("api", f"repos/{REPO}/issues/{number}")
    current = labels(issue)
    if "pull_request" in issue or issue["state"] != "open" or "hold" in current:
        raise RuntimeError("仅处理未暂停的开放 issue")
    target = "agent:ready" if actions else "agent:local"
    states = {name for name in current if name.startswith("agent:")}
    if states == {target}:
        print(f"#{number} 已为 {target}，无需重复分派")
        return
    if states - {"agent:triage", "agent:found"}:
        raise RuntimeError(f"已有分工或状态冲突，不能重新认领：{sorted(states)}")
    print(f"#{number} {', '.join(sorted(states)) or '未分流'} → {target}")
    if execute:
        removals = [arg for name in sorted(states) for arg in ("--remove-label", name)]
        gh("issue", "edit", str(number), "-R", REPO, *removals, "--add-label", target)
        print(f"#{number} 已分派到 {target}")


def snapshot(number):
    fields = ("state,isDraft,isCrossRepository,baseRefName,baseRefOid,headRefOid,"
              "mergeable,mergeStateStatus,labels,autoMergeRequest,reviewDecision")
    pr = gh("pr", "view", str(number), "-R", REPO, "--json", fields)
    if (pr["state"] != "OPEN" or pr["isDraft"] is not False or
            pr["isCrossRepository"] is not False or pr["baseRefName"] != "develop"):
        raise RuntimeError("只允许同仓库、目标为 develop 的开放非草稿 PR")
    if "risk:high" not in labels(pr) or "hold" in labels(pr) or pr["autoMergeRequest"] is not None:
        raise RuntimeError("须有 risk:high，且不能有 hold 或已开启自动合并")
    if pr["mergeable"] != "MERGEABLE" or pr["mergeStateStatus"] != "CLEAN" or pr["reviewDecision"] in (
        "CHANGES_REQUESTED", "REVIEW_REQUIRED"
    ):
        raise RuntimeError(f"PR 暂不可合并（{pr['mergeStateStatus']}），检查审批、CI 和分支同步状态")
    for oid in (pr["baseRefOid"], pr["headRefOid"]):
        if not re.fullmatch(r"[0-9a-f]{40}", oid):
            raise RuntimeError("无法确认完整提交 SHA")
    return pr["baseRefOid"], pr["headRefOid"]


def approved_by(number, head):
    # --required 读取仓库实时必需项。规则漏配时仍保留九项下限，新增项同样必须通过。
    checks = gh("pr", "checks", str(number), "-R", REPO, "--required",
                "--json", "name,state,description")
    if any(c["state"] != "SUCCESS" for c in checks):
        raise RuntimeError("存在尚未成功的必需检查")
    by_name = {c["name"]: c for c in checks}
    if REQUIRED - by_name.keys() or len(by_name) != len(checks):
        raise RuntimeError("必需检查缺失或重名")
    review = by_name["claude-review"]["description"] or ""
    if not review.startswith(("no blocking issues", "carried from ")):
        raise RuntimeError("缺少通过的 Claude Review 结论，依赖豁免不能代替实际审查")
    # 无高风险标签时 pr-gate 也会写 success，必须确认是当前 SHA 的高风险批准。
    gate = by_name["risk-gate"]["description"] or ""
    match = re.fullmatch(r"risk:high approved by ([A-Za-z0-9-]+) at " + head[:7], gate)
    if not match:
        raise RuntimeError("未找到当前提交的高风险批准状态")
    login = match[1]
    pages = gh("api", f"repos/{REPO}/issues/{number}/comments?per_page=100",
               "--paginate", "--slurp")
    for page in pages:
        for comment in page:
            user = comment.get("user") or {}
            if user.get("type") != "User" or user.get("login") != login:
                continue
            approval = re.fullmatch(r"/approve\s+([0-9a-f]{7,40})", comment["body"].strip())
            if approval and head.startswith(approval[1]):
                permission = gh("api", f"repos/{REPO}/collaborators/{login}/permission")
                if permission["permission"] in {"admin", "maintain", "write"}:
                    return login
                raise RuntimeError("审批人当前没有写权限")
    raise RuntimeError("没有与风险检查匹配的维护者批准评论")


def merge(number, execute=False):
    base, head = snapshot(number)
    login = approved_by(number, head)
    if snapshot(number) != (base, head):
        raise RuntimeError("核验期间 base 或 head 发生变化，请重新检查")
    print(f"#{number} {head} 已由 {login} 批准，必需检查通过")
    if execute:
        gh("pr", "merge", str(number), "-R", REPO, "--merge", "--match-head-commit", head)
        print(f"#{number} 已合入 develop")


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("operation", choices=("start", "merge"))
    parser.add_argument("number", type=int, help="单个 issue 或 PR 编号")
    parser.add_argument("--actions", action="store_true", help="仅开工时指定分派给 Actions")
    parser.add_argument("--execute", action="store_true", help="执行已授权的操作，省略仅预检")
    args = parser.parse_args()
    if args.number <= 0 or (args.operation == "merge" and args.actions):
        parser.error("编号须为正整数，--actions 只适用于 start")
    if args.execute and os.environ.get("GITHUB_ACTIONS") == "true":
        parser.error("该入口只供本地 agent 执行，Actions 任务沿用原有权限")
    if not args.execute:
        print("只读预检，不修改 GitHub")
    try:
        if args.operation == "start":
            start(args.number, args.actions, args.execute)
        else:
            merge(args.number, args.execute)
    except (RuntimeError, OSError, ValueError, KeyError, TypeError) as exc:
        sys.exit(f"已停止：{exc}")


if __name__ == "__main__":
    main()
