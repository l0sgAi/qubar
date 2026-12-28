"""用冻结前端的真实父历史预演变更选择和语义化版本，无需部署权限。"""
import subprocess
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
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


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as temp:
        repo = Path(temp) / "repo"
        subprocess.run(["git", "clone", "--quiet", "--shared", "--no-checkout", ROOT, repo], check=True)
        rehearse(repo)
        major = Path(temp) / "major"
        subprocess.run(["git", "clone", "--quiet", "--shared", "--no-checkout", "--no-tags", ROOT, major], check=True)
        rehearse_first_major(major)
