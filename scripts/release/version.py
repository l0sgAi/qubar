"""产品版本选择。正式运行只接受当前 main 合并的已核实标题。"""
from pathlib import Path
import re
import subprocess
import sys

from common import REPO, ROOT, TAG, api, git, require, resolve


def requested(title):
    match = re.match(r"(?i)^release:\s*(\S+)", title)
    if not match:
        return None
    token = match[1]
    # “release: 修复登录”或“release: D1 ...”仍使用原推导。疑似填错版本须报错。
    if not re.match(r"(?i)^(?:v(?:[0-9.]|$)|[0-9]+\.)", token):
        return None
    require(re.fullmatch(TAG, token) and all(str(int(n)) == n for n in token[1:].split(".")),
            "发版 PR 标题的版本格式应为 release: vX.Y.Z 描述，数字不能有前导零")
    require(not re.match(r"(?i)\s+(?:release:\s*)?v[0-9]", title[match.end():]), "标题中有多个版本")
    return token


def release_pr(repo, sha, preview):
    """预演用待合并的双亲，正式运行额外核对已合并的 SHA 和不可变的合并消息。"""
    parents = git("show", "-s", "--format=%P", sha, repo=repo).split()
    if preview:
        rows = api("pulls?base=main&state=open&per_page=100", pages=True)
        matches = [pr for pr in rows if pr["state"] == "open" and
                   [pr["base"]["sha"], pr["head"]["sha"]] == parents]
    else:
        rows = api(f"commits/{sha}/pulls?per_page=100", pages=True)
        matches = [pr for pr in rows if pr["base"]["ref"] == "main" and
                   pr["merged_at"] and pr["merge_commit_sha"] == sha]
    require(len(matches) <= 1, "同一候选关联了多份发版 PR，无法定版")
    if not preview:
        subject, _, body = git("show", "-s", "--format=%s%n%b", sha, repo=repo).partition("\n")
        number = re.match(r"^Merge pull request #([0-9]+) from ", subject)
        if number:
            require(matches and matches[0]["number"] == int(number[1]), "无法核实当前合并对应的发版 PR")
        frozen = requested(body.partition("\n")[0]) if len(parents) == 2 else None
        require(matches or not frozen, "合并消息中存在版本，但无法核实发版 PR")
    if not matches:
        return None
    pr = matches[0]
    base, head = pr["base"], pr["head"]
    require(base["ref"] == "main" and all((side["repo"] or {}).get("full_name") == REPO for side in (base, head))
            and [base["sha"], head["sha"]] == parents and type(pr["number"]) is int,
            "发版 PR 与仓库或候选双亲不符，请使用 Create a merge commit")
    if not preview:
        # 本仓库使用 GitHub 默认合并消息，正文首行包含 PR 标题。标题可编辑，禁止重试时换号。
        require(requested(pr["title"]) == frozen, "发版 PR 与合并提交中的版本不一致")
    return pr


def choose(repo, ref, *, mode="offline", title=None):
    """只返回可信的版本和来源，不输出远端标题。离线预演可直接传入拟定标题。"""
    sha = resolve(ref, repo)
    require(mode in {"release", "preview", "offline"} and (mode == "offline" or title is None), "版本来源无效")
    tag = git("tag", "--points-at", sha, "--list", "v[0-9]*", repo=repo)
    if tag:
        require(re.fullmatch(TAG, tag), "候选上的产品标签格式错误或不唯一")
        if mode == "release":
            record = api("releases/tags/" + tag)
            require(record["tag_name"] == tag and not record["draft"] and not record["prerelease"]
                    and record["target_commitish"] == sha, "当前标签缺少同一提交的正式发布记录")
        return tag, tag, "published"

    pr = release_pr(repo, sha, mode == "preview") if mode != "offline" else None
    manual = requested(pr["title"] if pr else title or "")
    if manual:
        prev = git("describe", "--first-parent", "--tags", "--abbrev=0", "--match", "v[0-9]*", sha, repo=repo)
        require(re.fullmatch(TAG, prev), "前版不是正式产品标签")
        require(tuple(map(int, manual[1:].split("."))) > tuple(map(int, prev[1:].split("."))),
                f"人工版本 {manual} 必须大于前版 {prev}")
        target, source = manual, f"pr-{pr['number']}" if pr else "preview-title"
    else:
        raw = subprocess.check_output([ROOT / "scripts/next-version.sh", sha], cwd=repo, text=True)
        values = dict(line.split("=", 1) for line in raw.splitlines())
        prev, target, source = values["prev"], values["next"], "auto"
        require(not prev or re.fullmatch(TAG, prev), "前版不是正式产品标签")
        require(not target or re.fullmatch(TAG, target), "推导的目标版本格式错误")

    if target:
        require(not git("tag", "--list", target, repo=repo), f"产品标签 {target} 已占用")
    return prev, target, source


def preview_version(repo, base, head, *, live=False, title=None):
    # 与 changes 一样，只有将更新 API 或 Pages 时才选择新产品版本。
    prev = git("describe", "--first-parent", "--tags", "--abbrev=0", "--match", "v[0-9]*", base, repo=repo)
    scope = subprocess.check_output([sys.executable, ROOT / "scripts/release-plan.py", base, head, prev],
                                    cwd=repo, text=True)
    if not {"app=true", "web=true"}.intersection(scope.splitlines()):
        return prev, "", "non-product"
    return choose(repo, head, mode="preview" if live else "offline", title=title)


def main():
    prev, target, source = choose(Path.cwd(), "HEAD", mode="release")
    print(f"prev={prev}\nnext={target}\nsource={source}")
    if source == "published":
        print("published=true")


if __name__ == "__main__":
    try:
        main()
    except ValueError as error:
        sys.exit(f"无法定版：{error}")
