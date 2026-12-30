"""临时合并和本地制品的离线预演。没有真实发布接口。"""
import argparse
from pathlib import Path
import secrets
import subprocess
import tempfile

from acceptance import PERF, plan, report, save
from common import HERE, ROOT, digest, git, read, require, resolve, write
from sandbox import exercise, prepare_local
from scope import Sources, collect, notes
from version import preview_version

HISTORY = HERE / "fixtures/history.json"


def history(previous, head):
    sha = resolve(head)
    version = git("tag", "--points-at", sha, "--list", "v[0-9]*")
    if not version:
        version = subprocess.check_output([ROOT / "scripts/next-version.sh", sha], text=True).split("next=")[-1].strip()
    base = "4c9d852" if sha.startswith("9d16bf5") else previous
    return collect(previous, sha, base, version, Sources(read(HISTORY)))


def checkout(work, ref):
    git("clone", "--shared", "--no-checkout", "--quiet", str(ROOT), str(work))
    git("checkout", "-q", "--detach", resolve(ref), repo=work)
    return work


def candidate_tree(folder, base, head):
    old = checkout(folder / "previous", base)
    new = checkout(folder / "candidate", base)
    git("-c", "user.name=Rehearsal", "-c", "user.email=rehearsal@example.invalid",
        "-c", "commit.gpgSign=false", "merge", "--no-ff", "--no-edit", resolve(head), repo=new)
    return old, new


def rehearsal_sources(live, candidate, base, head):
    if not live:
        return Sources(read(HISTORY))
    # 尚未发布的合并及本地提交没有远端 PR，禁止用伪造的回执补齐。
    source = Sources()
    local = git("rev-list", head, "^" + base, "^" + resolve("origin/develop"), repo=candidate)
    for sha in local.splitlines():
        source.cache[f"commits/{sha}/pulls"] = []
    return source


def pending_baseline(candidate, base, tag):
    # 只能在已移除远端的临时副本中模拟尚未打标签的旧候选。正式发布仍强制核实正式版清单。
    require(not git("remote", repo=candidate) and tag == "v0.10.2" and
            base == "9d16bf582d2eaf23e2a9eea854061e9ee44a26e0", "只允许预演指定旧候选")
    require(not git("tag", "--list", tag, repo=candidate), "已有标签，请按正式基线执行")
    git("tag", tag, base, repo=candidate)


def isolated(args, out):
    with tempfile.TemporaryDirectory() as temp:
        folder = Path(temp)
        previous, candidate = candidate_tree(folder, args.base, args.head)
        h = resolve("HEAD", candidate)
        p = resolve("HEAD", previous)
        if args.pending_base:
            git("remote", "remove", "origin", repo=candidate)
            pending_baseline(candidate, p, args.pending_base)
            print("仅预演旧候选已经完成的假设，未向远端发布", args.pending_base, flush=True)
        prev, version, source = preview_version(candidate, p, h, live=args.live, title=args.title)
        print(f"prev={prev} next={version} source={source}", flush=True)
        if args.version_only:
            return
        scope = collect(prev, h, p, version or prev, rehearsal_sources(args.live, candidate, p, h), candidate)
        write(out / "delivery.json", scope)
        print("已采集", len(scope["requirements"]), "条，范围缺口", scope["gaps"], flush=True)
        old, prev_tar = prepare_local(previous, folder / "old")
        new, tar = prepare_local(candidate, folder / "new")
        # 本地未发布 PR 无远端收据。可演练所有适配器，不能伪造需求或人工验收。
        metadata = dict(mode="rehearsal", sha=h, run_id=secrets.randbits(48) + 1, attempt=1)
        ident = dict(sha=h, previous=prev, version=scope["version"], image_digest=new, pages_sha256=digest(tar.read_bytes()),
                     previous_image=old, previous_pages=digest(prev_tar.read_bytes()), app=True, web=True)
        policy = dict(PERF)
        if args.inject_regression:
            policy["thresholds"] = {"p95_ms": 30, "error_rate": 0.01, "p95_increase": 0.1, "throughput_drop": 0.15}
        if args.cdc:
            scope["paths"].append("fixture/cdc")
        if args.inject_regression:
            scope["paths"].append("fixture/loadtest/regression")
        frozen = plan(scope, ident, metadata, policy)
        write(out / "plan.json", frozen)
        write(out / "delivery.json", scope)
        write(out / "notes.md", notes(scope))
        proof = exercise(frozen, candidate, previous, old, new, prev_tar, tar, inject=args.inject_regression)
        data = report(scope, frozen, proof)
        save(out, data)
        abnormal = {}
        for case in frozen["selected"]:
            if case in ("accounts", "smoke", "external"):
                continue
            value = data["checks"][case]
            expected = "FAIL" if case == "performance" and args.inject_regression else "PASS"
            if value["result"] != expected or (expected == "FAIL" and value["reason"] != "REGRESSION"):
                abnormal[case] = value["reason"]
        print("演练结果", data["summary"], "未通过检查", abnormal)
        print("本地不放行生产，详见", out / "acceptance.md")
        require(not abnormal, "隔离实测未满足场景断言")
        if args.live:
            require(data["gates"]["deploy"]["allow"], "候选仍有部署阻塞，详见验收报告")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mode", choices=["history", "isolated"], required=True)
    parser.add_argument("--from", dest="prev")
    parser.add_argument("--to", dest="head")
    parser.add_argument("--head", dest="head")
    parser.add_argument("--base", default="origin/main")
    parser.add_argument("--out", type=Path, default=ROOT / "tmp" / ("rehearsal-" + secrets.token_hex(5)))
    parser.add_argument("--live", action="store_true", help="只读采集本仓 GitHub 需求与合并来源")
    parser.add_argument("--title", help="离线预演使用的发版 PR 标题")
    parser.add_argument("--version-only", action="store_true", help="试合并并显示定版结果，不构建或部署")
    parser.add_argument("--pending-base", choices=["v0.10.2"], help="仅在临时副本模拟原候选已收尾")
    parser.add_argument("--inject-regression", action="store_true")
    parser.add_argument("--cdc", action="store_true")
    args = parser.parse_args()
    require(not (args.live or args.pending_base or args.title is not None or args.version_only)
            or args.mode == "isolated", "仅隔离预演可使用实时材料、拟定标题或假设基线")
    require(not args.live or args.title is None, "实时预演使用 GitHub 标题，不接受本地覆盖")
    if not args.version_only:
        args.out.mkdir(parents=True, exist_ok=False)
    if args.mode == "history":
        s = history(args.prev, args.head)
        write(args.out / "delivery.json", s)
        write(args.out / "notes.md", notes(s))
        print("历史回放", s["version"], {k: v["prs"] for k, v in s["changes"].items()}, args.out)
    else:
        isolated(args, args.out)


if __name__ == "__main__":
    main()
