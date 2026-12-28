"""qubar 本地 agent 的开发流程。默认只读，操作范围由人工指令确定。"""

import argparse
import json
import os
import re
import subprocess
import sys
from pathlib import Path

REPO = "l0sgAi/qubar"
REQUIRED = {"go", "db", "image", "iac", "gitleaks", "integration", "web",
            "risk-gate", "claude-review"}


def gh(*args):
    result = subprocess.run(["gh", *args], capture_output=True, text=True)
    if args[:2] == ("pr", "checks") and result.returncode in (0, 1, 8) and result.stdout.strip():
        return json.loads(result.stdout)
    if result.returncode:
        raise RuntimeError(result.stderr.strip() or "GitHub 调用失败")
    if args[0] == "api" or "--json" in args:
        return json.loads(result.stdout)
    return result.stdout.strip()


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


def view(number):
    fields = ("state,isDraft,isCrossRepository,baseRefName,baseRefOid,headRefOid,"
              "mergeable,mergeStateStatus,labels,autoMergeRequest,reviewDecision,body")
    pr = gh("pr", "view", str(number), "-R", REPO, "--json", fields)
    return pr


def eligible(pr):
    if (pr["state"] != "OPEN" or pr["isDraft"] is not False or
            pr["isCrossRepository"] is not False or pr["baseRefName"] != "develop"):
        raise RuntimeError("只允许同仓库、目标为 develop 的开放非草稿 PR")
    if "hold" in labels(pr):
        raise RuntimeError("PR 已暂停")


def snapshot(number, approving=False):
    pr = view(number)
    eligible(pr)
    if "risk:high" not in labels(pr) or pr["autoMergeRequest"] is not None:
        raise RuntimeError("须有 risk:high，且不能有 hold 或已开启自动合并")
    states = {"CLEAN", "BLOCKED"} if approving else {"CLEAN"}
    if pr["mergeable"] != "MERGEABLE" or pr["mergeStateStatus"] not in states or pr["reviewDecision"] in (
        "CHANGES_REQUESTED", "REVIEW_REQUIRED"
    ):
        raise RuntimeError(f"PR 暂不可合并（{pr['mergeStateStatus']}），检查审批、CI 和分支同步状态")
    for oid in (pr["baseRefOid"], pr["headRefOid"]):
        if not re.fullmatch(r"[0-9a-f]{40}", oid):
            raise RuntimeError("无法确认完整提交 SHA")
    return pr["baseRefOid"], pr["headRefOid"]


def checks_for(number):
    # --required 读取仓库实时必需项。规则漏配时仍保留九项下限，新增项同样必须通过。
    checks = gh("pr", "checks", str(number), "-R", REPO, "--required",
                "--json", "name,state,description,link")
    return checks


def approved_by(number, head):
    checks = checks_for(number)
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
    agent = re.fullmatch(rf"agent PR#{number} {head} by ([A-Za-z0-9-]+)", gate)
    if agent:
        link = by_name["risk-gate"]["link"]
        run = re.fullmatch(rf"https://github.com/{REPO}/actions/runs/([0-9]+)", link or "")
        if not run:
            raise RuntimeError("缺少可核验的 Agent 审批记录")
        record = gh("api", f"repos/{REPO}/actions/runs/{run[1]}")
        login = agent[1]
        if (record["display_title"] != f"Agent PR#{number} {head}"
                or record["path"] != ".github/workflows/pr-gate.yml" or record["head_branch"] != "main"
                or record["event"] != "workflow_dispatch" or record["conclusion"] != "success"
                or record["run_attempt"] != 1 or record["actor"]["login"] != login
                or record["actor"]["type"] != "User" or record["head_repository"]["full_name"] != REPO
                or gh("api", f"repos/{REPO}/collaborators/{login}/permission")["permission"]
                not in {"admin", "maintain", "write"}):
            raise RuntimeError("Agent 审批来源或权限无效")
        return f"Agent（{login}）"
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


def merge(number, execute=False, expected=None):
    base, head = snapshot(number)
    if expected is not None and head != expected:
        raise RuntimeError("提交已变化，须重新核验")
    login = approved_by(number, head)
    if snapshot(number) != (base, head):
        raise RuntimeError("核验期间 base 或 head 发生变化，请重新检查")
    print(f"#{number} {head} 已由 {login} 批准，必需检查通过")
    if execute:
        gh("pr", "merge", str(number), "-R", REPO, "--merge", "--match-head-commit", head)
        print(f"#{number} 已合入 develop")


def approve(number, sha, source, execute=False):
    if not re.fullmatch(r"chat:[A-Za-z0-9_-]{1,80}", source or ""):
        raise RuntimeError("须提供明确的全流程对话授权引用")
    _, head = snapshot(number, approving=True)
    if sha != head:
        raise RuntimeError("必须指定当前完整 head SHA")
    if execute:
        gh("workflow", "run", "pr-gate.yml", "-R", REPO, "--ref", "main",
           "-f", f"pr={number}", "-f", f"agent_sha={head}", "-f", f"source={source}")
    print(f"#{number} Agent 审批请求 {head}，以 risk-gate 最终结果为准")


def create_pr(number, title, body_file, execute=False):
    issue = gh("api", f"repos/{REPO}/issues/{number}")
    if ("pull_request" in issue or issue["state"] != "open" or "hold" in labels(issue)
            or "agent:local" not in labels(issue)):
        raise RuntimeError("只能为已认领且未暂停的本地任务建 PR")
    if not title or not body_file or not linked(Path(body_file).read_text(), number):
        raise RuntimeError("提供 --title 和含独立一行 Closes #N 的 --body-file")
    branch = subprocess.check_output(["git", "branch", "--show-current"], text=True).strip()
    if not branch.startswith(("feature/", "fix/")):
        raise RuntimeError("请在本地功能或修复分支执行")
    if execute:
        print(gh("pr", "create", "-R", REPO, "--base", "develop", "--head", branch,
                 "--title", title, "--body-file", body_file))
        gh("issue", "edit", str(number), "-R", REPO, "--remove-label", "agent:local", "--add-label", "agent:review")


def linked(body, issue):
    return bool(issue and issue > 0 and re.findall(r"(?im)^Closes #([0-9]+)[ \t\r]*$", body) == [str(issue)])


def sync(number, execute=False):
    pr = view(number)
    eligible(pr)
    if pr["mergeStateStatus"] != "BEHIND":
        raise RuntimeError("只更新明确落后于 develop 的分支，冲突请在原分支修复")
    if execute:
        gh("api", f"repos/{REPO}/pulls/{number}/update-branch", "-X", "PUT",
           "-f", "expected_head_sha=" + pr["headRefOid"])
    print("同步后重新检查最新提交，不沿用原审批")


def finish(number, issue, sha, execute=False):
    """按当前状态推进一步。原会话负责修复，不能自动接受新提交。"""
    pr = view(number)
    if (not linked(pr["body"], issue) or pr["baseRefName"] != "develop" or pr["isCrossRepository"]
            or pr["headRefOid"] != sha or not re.fullmatch("[a-f0-9]{40}", sha or "") or "hold" in labels(pr)):
        raise RuntimeError("请核对 --issue、PR 范围、暂停标签和 --sha")
    item = gh("api", f"repos/{REPO}/issues/{issue}")
    if "pull_request" in item or "hold" in labels(item):
        raise RuntimeError("目标不是可处理的 issue")
    if pr["state"] == "OPEN":
        eligible(pr)
        if pr["mergeStateStatus"] == "BEHIND":
            return sync(number, execute)
        if "risk:high" not in labels(pr):
            print("等待低风险自动合并，使用 status 查询检查结果")
            return
        merge(number, execute, sha)
        if not execute:
            return
        pr = view(number)
    if (pr["state"] != "MERGED" or pr["headRefOid"] != sha or pr["baseRefName"] != "develop"
            or not linked(pr["body"], issue) or "hold" in labels(pr)):
        raise RuntimeError("尚未确认目标提交合入 develop")
    if item["state"] != "closed" and execute:
        # develop 不是默认分支，Closes 不一定自动关闭 issue。
        item = gh("api", f"repos/{REPO}/issues/{issue}")
        if "hold" in labels(item) or "agent:review" not in labels(item):
            raise RuntimeError("仅关闭未暂停、在审的关联任务")
        if item["state"] == "open":
            gh("issue", "close", str(issue), "-R", REPO, "--reason", "completed")
            item = gh("api", f"repos/{REPO}/issues/{issue}")
        if item["state"] != "closed":
            raise RuntimeError("未确认 issue 关闭")
    print(f"PR #{number} 已合入 develop，issue #{issue} {item['state']}")


def status(number):
    pr = view(number)
    pr.pop("body", None)
    checks = checks_for(number)
    print(json.dumps(dict(pr=pr, checks=checks, missing=sorted(REQUIRED - {c["name"] for c in checks})),
                     ensure_ascii=False, indent=2))


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("operation", choices=("start", "pr", "status", "sync", "approve", "merge", "finish"))
    parser.add_argument("number", type=int, help="start/pr 使用 issue 编号，其余使用 PR 编号")
    parser.add_argument("--actions", action="store_true")
    parser.add_argument("--execute", action="store_true", help="执行已授权操作，默认只读")
    parser.add_argument("--title")
    parser.add_argument("--body-file")
    parser.add_argument("--issue", type=int)
    parser.add_argument("--sha", help="核对过的完整 head SHA")
    parser.add_argument("--source", help="仅全流程授权，chat:<引用>，不得填对话正文")
    args = parser.parse_args()
    number, execute = args.number, args.execute
    if number <= 0 or (args.operation != "start" and args.actions):
        parser.error("编号须为正整数，--actions 只适用于 start")
    if args.operation in {"approve", "merge", "finish"} and not re.fullmatch("[0-9a-f]{40}", args.sha or ""):
        parser.error("必须指定 --sha 完整提交")
    if execute and os.environ.get("GITHUB_ACTIONS") == "true":
        parser.error("本地入口不供 Actions 使用")
    if not execute:
        print("只读预检，不修改 GitHub")
    try:
        operations = {
            "start": lambda: start(number, args.actions, execute),
            "pr": lambda: create_pr(number, args.title, args.body_file, execute),
            "status": lambda: status(number),
            "sync": lambda: sync(number, execute),
            "approve": lambda: approve(number, args.sha, args.source, execute),
            "merge": lambda: merge(number, execute, args.sha),
            "finish": lambda: finish(number, args.issue, args.sha, execute),
        }
        operations[args.operation]()
    except (RuntimeError, OSError, ValueError, KeyError, TypeError, subprocess.SubprocessError) as exc:
        sys.exit(f"已停止：{exc}")


if __name__ == "__main__":
    main()
