"""用冻结前端的真实父历史预演变更选择和语义化版本，无需部署权限。"""
import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path
from textwrap import dedent
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts/release"))
from version import choose, preview_version

SOURCE = "b8f551dc60f23a26835412fbd6a6008bab23d54a"
PREV = "v0.9.0"


def rehearse(repo):
    def run(*args):
        return subprocess.check_output(args, cwd=repo, text=True).strip()

    def git(*args):
        return run("git", *args)

    git("config", "user.email", "rehearsal@example.invalid")
    git("config", "user.name", "Release rehearsal")
    git("checkout", "-q", "--detach", PREV)
    git("read-tree", "--prefix=web/", "-u", SOURCE)
    imported = git("commit-tree", git("write-tree"), "-p", PREV, "-p", SOURCE, "-m", "chore: import history")
    git("reset", "-q", "--hard", imported)

    def check(base, expected, next_version=None):
        lines = run("python3", ROOT / "scripts/release-plan.py", base, "HEAD").splitlines()
        selected = {line.split("=")[0] for line in lines if line.endswith("=true")}
        assert selected == expected, (selected, expected)
        if "web" not in expected and "app" not in expected:
            assert preview_version(repo, base, "HEAD", title="release: v0.9.9") == (PREV, "", "non-product")
        if next_version is not None:
            version = run(ROOT / "scripts/next-version.sh", "HEAD")
            assert f"next={next_version}" == version.splitlines()[-1], version
        print(f"{git('log','-1','--format=%s')} → {','.join(sorted(selected)) or '无组件变更'}；版本 {next_version or '无自动发布'}")

    check(PREV, {"imported"}, "")
    cases = [
        ("fix(web): first frontend fix", ["web/src/probe.js"], {"web"}, "v0.9.1"),
        ("fix(api): first API fix", ["pkg/probe.go"], {"app"}, "v0.9.1"),
        ("feat: mixed product change", ["pkg/probe.go", "web/src/probe.js"], {"web", "app"}, "v0.10.0"),
        ("fix: cross-component contract", ["docs/api/probe.md"], {"web", "app"}, "v0.9.1"),
        ("chore: database migration", ["migrations/probe.sql"], {"db"}, None),
        ("chore: release workflow", [".github/workflows/release.yml"], {"infra"}, None),
        ("docs: contributor notes", ["web/README.md", "docs/guide.md"], set(), None),
    ]
    for title, files, selected, version in cases:
        git("reset", "-q", "--hard", imported)
        for name in files:
            with (repo / name).open("a") as stream:
                stream.write("\nrelease rehearsal\n")
        git("add", "--", *files)
        git("commit", "-qm", title)
        check(imported, selected, version)
        assert run(ROOT / "scripts/product-log.sh", PREV, "HEAD", "%s") == title


def rehearse_first_major(repo):
    """空标签的临时克隆复用真实 main 历史，所有模拟标签仅存在于此克隆。"""
    def git(*args):
        return subprocess.check_output(["git", *args], cwd=repo, text=True).strip()

    def commit(title, *parents):
        args = [part for parent in parents for part in ("-p", parent)]
        return git("commit-tree", git("write-tree"), *args, "-m", title)

    def check(rev, prev="", nxt="", error=None):
        p = subprocess.run([ROOT / "scripts/next-version.sh", rev], cwd=repo, text=True, capture_output=True)
        if error:
            assert p.returncode != 0 and not p.stdout and error in p.stderr, p
        else:
            assert p.returncode == 0 and p.stdout == f"prev={prev}\nnext={nxt}\n", p

    git("config", "user.email", "rehearsal@example.invalid")
    git("config", "user.name", "Release rehearsal")
    main = "9d16bf582d2eaf23e2a9eea854061e9ee44a26e0"
    git("read-tree", main)
    develop = commit("chore: develop")
    (repo / "probe").write_text("feature\n")
    git("add", "probe")
    feature = commit("feat: product change", develop)
    unpinned = commit("merge without pin", main, feature)
    pin = Path("scripts/release/policy/v1.0.0")
    (repo / pin).parent.mkdir(parents=True)
    (repo / pin).write_bytes((ROOT / pin).read_bytes())
    git("add", str(pin))
    branch = commit("chore: pin first major release", feature)
    candidate = commit("merge develop", main, branch)
    check(candidate, error="首父提交")
    git("tag", "v0.10.1", "20d81385a6dba7156ab0bad78bd0d195602543b4")
    check(main, "v0.10.1", "v0.10.2")
    check(candidate, error="首父提交")
    git("tag", "v0.10.2", main + "^1")
    check(candidate, error="首父提交")
    git("tag", "-d", "v0.10.2")
    git("tag", "v0.10.2", main)
    check(main)
    check(unpinned, "v0.10.2", "v0.11.0")
    check(commit("merge feature", develop, branch), "", "v0.1.0")
    check(commit("merge unreviewed pin", main, feature), error="定版标记")
    check(commit("merge other base", unpinned, branch), error="首父提交")
    check(commit("feat: single parent", main), error="首父提交")
    (repo / pin).write_text("invalid\n")
    git("add", str(pin))
    check(commit("merge invalid pin", main, commit("fix: invalid pin", branch)), error="定版标记")
    # 工作树被修改不应干扰同一候选重试。已正式打标时跳过，相同目标版本不得另发。
    check(candidate, "v0.10.2", "v1.0.0")
    check(candidate, "v0.10.2", "v1.0.0")
    assert not git("tag", "--list", "v1.0.0")
    git("read-tree", candidate)
    git("tag", "v1.0.0", candidate)
    check(candidate)
    check(commit("another candidate", main, branch), error="已指向其他提交")
    for title, version in (("fix: patch", "v1.0.1"), ("feat: minor", "v1.1.0"), ("feat!: major", "v2.0.0")):
        check(commit(title, candidate), "v1.0.0", version)
    print("v1.0.0 定版、基线与标记校验、历史回放、重试、冲突和后续升级通过")


def rehearse_manual(repo):
    """在无远端的临时仓库校验版本归属。只有 GitHub 元数据使用替身。"""
    def git(*args):
        return subprocess.check_output(["git", *args], cwd=repo, text=True).strip()

    def fails(reason, *args, **kwargs):
        try:
            choose(repo, *args, **kwargs)
        except ValueError as error:
            assert reason in str(error), error
        else:
            raise AssertionError(f"应拒绝：{reason}")

    git("init", "-q")
    git("config", "user.email", "rehearsal@example.invalid")
    git("config", "user.name", "Release rehearsal")
    tree = git("write-tree")
    base = git("commit-tree", tree, "-m", "release: v1.1.0")
    git("tag", "v1.1.0", base)
    head = git("commit-tree", tree, "-p", base, "-m", "feat: mixed product change")
    title = "release: v1.1.1 全站综合搜索、智能搜索与机器人检索改进"
    sha = git("commit-tree", tree, "-p", base, "-p", head, "-m", "Merge pull request #433 from l0sgAi/develop",
              "-m", title)
    info = {"full_name": "l0sgAi/qubar"}
    pr = dict(number=433, title=title, state="closed", merged_at="2026-12-30T12:00:00Z", merge_commit_sha=sha,
              base=dict(repo=info, ref="main", sha=base), head=dict(repo=info, ref="develop", sha=head))
    manual = ("v1.1.0", "v1.1.1", "pr-433")
    auto = ("v1.1.0", "v1.2.0", "auto")
    assert choose(repo, sha, title=title) == (*manual[:2], "preview-title")
    for ordinary in ("release: D1 调整部署", "release: Vue 前端优化", "release: Vite 升级",
                     "release: 2026-12-30 常规发布", "fix: 兼容 release: v9.0.0"):
        assert choose(repo, sha, title=ordinary) == auto
    marker = repo / "must-not-exist"
    assert choose(repo, sha, title=f"release: v1.1.10 $(touch {marker})")[1] == "v1.1.10"
    assert not marker.exists()
    for value in ("v1.1", "v1.a.2", "v01.1.1", "v1.1.1-rc.1", "v1.1.1+build", "1.1.1", "v1.1.1;echo"):
        fails("格式", sha, title="release: " + value)
    fails("多个版本", sha, title="release: v1.1.1 v1.2.0")
    for value in ("v1.1.0", "v1.0.99"):
        fails("必须大于", sha, title="release: " + value)

    with patch("version.api") as lookup:
        lookup.return_value = [dict(pr, state="open", merged_at=None, draft=True, merge_commit_sha=None)]
        assert choose(repo, sha, mode="preview") == manual
        lookup.assert_called_with("pulls?base=main&state=open&per_page=100", pages=True)
        # 实现 PR 和旧的 main PR 均不能给本次合并定版。
        lookup.return_value = [dict(pr, base=dict(pr["base"], ref="develop")), dict(pr, merge_commit_sha=base)]
        assert choose(repo, head, mode="release") == auto
        fails("无法核实", sha, mode="release")
        lookup.return_value.append(pr)
        for _ in range(2):
            assert choose(repo, sha, mode="release") == manual
            lookup.assert_called_with(f"commits/{sha}/pulls?per_page=100", pages=True)
        lookup.return_value = [pr, dict(pr, number=434)]
        fails("多份", sha, mode="release")
        for other in (dict(pr["head"], sha=base), dict(pr["head"], repo={"full_name": "fork/qubar"})):
            lookup.return_value = [dict(pr, head=other)]
            fails("双亲", sha, mode="release")
        for renamed in ("release: v1.2.0", "release: 改动"):
            lookup.return_value = [dict(pr, title=renamed)]
            fails("版本不一致", sha, mode="release")
        lookup.side_effect = ValueError("GitHub 请求失败")
        fails("GitHub 请求失败", sha, mode="release")
        # 已发布提交不再依赖可编辑的 PR 标题。未合入的目标号冲突时也不能自动改号。
        git("tag", "v1.1.1", head)
        fails("已占用", sha, title=title)
        git("tag", "-d", "v1.1.1")
        git("tag", "v1.1.1", sha)
        lookup.side_effect = None
        published = dict(tag_name="v1.1.1", target_commitish=sha, draft=False, prerelease=False)
        for invalid in (dict(published, target_commitish=base), dict(published, draft=True),
                        dict(published, prerelease=True)):
            lookup.return_value = invalid
            fails("正式发布记录", sha, mode="release")
        lookup.return_value = published
        assert choose(repo, sha, mode="release") == ("v1.1.1", "v1.1.1", "published")
        lookup.assert_called_with("releases/tags/v1.1.1")
    print("人工指定、自动推导、来源冲突、重试与同版重部署通过")


def rehearse_drafts(repo):
    """执行 changes 的实际草稿检查。临时仓库没有远端，GitHub 只返回指定的测试记录。"""
    workflow = (ROOT / ".github/workflows/release.yml").read_text()
    step = workflow.split("      - id: draft\n", 1)[1].split("      # changes 成功", 1)[0]
    script = dedent(step.split("        run: |\n", 1)[1])
    assert "shell: bash" in step
    sha = subprocess.check_output(["git", "rev-parse", "v1.1.1"], cwd=repo, text=True).strip()
    subprocess.run(["git", "update-ref", "refs/remotes/origin/main", sha], cwd=repo, check=True)
    output = repo / "outputs"
    draft = dict(tag_name="v1.1.2", draft=True, target_commitish=sha, assets=[])
    complete = dict(draft, assets=[dict(name="candidate.json", state="uploaded")])

    def check(drafts, expected=None):
        output.write_text("")
        env = dict(GITHUB_SHA=sha, GITHUB_OUTPUT=str(output), NEXT="v1.1.2", DRAFTS=json.dumps(drafts))
        command = 'gh() { [[ "$DRAFTS" != null ]] || return 1; printf "%s" "$DRAFTS"; }\n' + script
        process = subprocess.run(["bash", "-eo", "pipefail", "-c", command], cwd=repo, text=True,
                                 capture_output=True, env={"PATH": os.environ["PATH"], **env, "PRODUCT": "false", "WEB": "false",
                                                           "ROLLBACK": "false", "PUBLISHED": "false"})
        if expected is None:
            assert process.returncode != 0 and not output.read_text(), process
        else:
            assert process.returncode == 0 and output.read_text().strip() == "reuse=" + expected, process

    check([], "false")
    check([draft], "false")
    check([complete], "true")
    check([dict(draft, target_commitish="a" * 40)])
    check([dict(draft, tag_name="v1.2.0")])
    check([dict(complete, target_commitish="a" * 40, tag_name="v1.2.0")])
    check(None)
    print("同候选完整和中断重试、跨提交草稿、跨版本冲突与 API 失败检查通过")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as temp:
        repo = Path(temp) / "repo"
        subprocess.run(["git", "clone", "--quiet", "--shared", "--no-checkout", ROOT, repo], check=True)
        rehearse(repo)
        major = Path(temp) / "major"
        subprocess.run(["git", "clone", "--quiet", "--shared", "--no-checkout", "--no-tags", ROOT, major], check=True)
        rehearse_first_major(major)
        manual = Path(temp) / "manual"
        manual.mkdir()
        rehearse_manual(manual)
        rehearse_drafts(manual)
