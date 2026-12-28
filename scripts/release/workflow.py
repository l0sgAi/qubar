"""只由 main 发布工作流调用。测试任务不接收 Release 写入令牌。"""
import argparse
import os
from pathlib import Path
import re
import subprocess
import tempfile

from acceptance import challenge, plan, receipt, report, save
from common import (ROOT, REPO, TAG, DIGEST, api, canonical, decode, digest, fingerprint,
                    git, github, read, require, resolve, run_link, run_meta, write)
from sandbox import exercise, docker
from scope import Sources, collect, notes

ENV = os.environ


def output(key, value):
    require(re.fullmatch(r"[a-zA-Z0-9/_-]+", str(value)), "非法输出")
    with open(ENV["GITHUB_OUTPUT"], "a") as handle:
        print(f"{key}={value}", file=handle)


def summary(text):
    with open(ENV["GITHUB_STEP_SUMMARY"], "a") as handle:
        print(text, file=handle)


def formal(tag):
    require(re.fullmatch(TAG, tag), "非正式产品标签")
    record = api("releases/tags/" + tag)
    require(not record["draft"] and not record["prerelease"] and record["tag_name"] == tag, "上一版未正式发布")
    require(api("releases/latest")["tag_name"] == tag, "Latest 与产品基线不符")
    return resolve(tag)


def download(tag, name, dest):
    github("release", "download", tag, "--pattern", name, "--dir", str(dest))
    return dest / name


def previous(tag, folder):
    sha = formal(tag)
    restore = "web-baseline-v0.9.0" if tag == "v0.9.0" else tag
    manifest = read(download(restore, "manifest.json", folder))
    require(manifest["sha"] == sha and re.fullmatch(r"ghcr\.io/l0sgai/qubar@sha256:" + DIGEST, manifest["image"]),
            "恢复点镜像或提交不符")
    return manifest


def prepare(folder, meta):
    tag = ENV["PREV"]
    head = meta["sha"]
    if ENV.get("ROLLBACK") == "true":
        scope = {"sha": head, "changes": {}, "version": tag, "previous": tag}
        write(folder / "delivery.json", scope)
        output("scope_hash", fingerprint(scope))
        return
    formal(tag)
    scope = collect(tag, head, ENV["BASE"], ENV["NEXT"], Sources())
    write(folder / "delivery.json", scope)
    write(folder / "notes.md", notes(scope))
    output("scope_hash", fingerprint(scope))


def identity(scope, manifest):
    previous_image = manifest["image"].split("@")[1]
    return {"sha": scope["sha"], "previous": scope["previous"], "version": scope["version"],
            "app": ENV["APP"] == "true", "web": ENV["WEB"] == "true",
            "image_digest": ENV["DIGEST"] or previous_image, "previous_image": previous_image,
            "previous_pages": manifest["pages"]["sha256"], "pages_sha256": ENV["PAGES_HASH"]}


def inputs(folder, meta):
    scope = read(folder / "delivery.json")
    require(fingerprint(scope) == ENV["SCOPE_HASH"] and scope["previous"] == ENV["PREV"] and
            scope["version"] == ENV["NEXT"], "候选范围摘要不符")
    manifest = read(folder / "manifest.json")
    require(manifest["sha"] == scope["previous_sha"], "上一版不匹配")
    frozen = plan(scope, identity(scope, manifest), meta)
    return scope, frozen


def stage_inputs(folder, meta):
    scope = read(folder / "delivery.json")
    require(scope["sha"] == meta["sha"] and scope["previous"] == ENV["PREV"], "候选提交或上版错误")
    manifest = previous(scope["previous"], folder)
    require(manifest["sha"] == scope["previous_sha"], "正式版摘要不符")
    frozen = plan(scope, identity(scope, manifest), meta)
    for capability in ("es", "cdc"):
        from acceptance import CASES
        output(capability, str(any(CASES[c][1] == capability or (c in ("cdc", "browser") and capability == "es") for c in frozen["selected"])).lower())
    for d in set((frozen["identity"]["image_digest"], frozen["identity"]["previous_image"])):
        docker("pull", "ghcr.io/l0sgai/qubar@" + d, timeout=480)
    restore = scope["previous"] if scope["previous"] != "v0.9.0" else "web-baseline-v0.9.0"
    download(restore, "pages.tar", folder)


def run_tests(folder, meta):
    scope, frozen = inputs(folder, meta)
    write(folder / "plan.json", frozen)
    with tempfile.TemporaryDirectory() as tmp:
        directory = Path(tmp)
        git("clone", "-q", "--shared", "--no-checkout", str(ROOT), str(directory))
        git("checkout", "-q", "--detach", scope["previous_sha"], repo=directory)
        images = ["ghcr.io/l0sgai/qubar@" + frozen["identity"][k] for k in ("previous_image", "image_digest")]
        proof = exercise(frozen, ROOT, directory, *images, folder / "pages.tar", folder / "artifact.tar")
    write(folder / "proof.json", proof)
    output("proof_hash", fingerprint(proof))


def checked(folder, meta):
    scope, frozen = inputs(folder, meta)
    require(read(folder / "plan.json") == frozen, "验收计划已变化")
    evidence = read(folder / "proof.json")
    require(fingerprint(evidence) == ENV["PROOF_HASH"] and all(r["case"] not in ("smoke", "accounts", "external")
            for r in evidence), "原始证据摘要或权限不符")
    return scope, frozen, evidence


def draft(scope):
    matches = [r for r in api("releases?per_page=100", pages=True) if r["tag_name"] == scope["version"]]
    require(len(matches) == 1, "草稿冲突")
    rel = matches[0]
    require(rel["draft"] and rel["target_commitish"] == scope["sha"] and
            (rel["body"] or "").replace("\r\n", "\n").count(notes(scope).strip()) == 1, "草稿生成区或 SHA 变化，保留人工内容并暂停")
    return rel


def upload(tag, paths, assets):
    """先核对远端同名资产，禁止全局覆盖。每轮报告名称含 run 和 attempt。"""
    known = {a["name"]: a for a in assets}
    for path in paths:
        expected = "sha256:" + digest(path.read_bytes())
        old = known.get(path.name)
        if old:
            require(old["state"] == "uploaded" and old["digest"] == expected, "同名附件冲突，保留旧证据")
        else:
            github("release", "upload", tag, str(path))
        with tempfile.TemporaryDirectory() as tmp:
            remote = download(tag, path.name, Path(tmp))
            require("sha256:" + digest(remote.read_bytes()) == expected, "附件回读不一致")


def check(folder, meta):
    scope, frozen, evidence = checked(folder, meta)
    result = report(scope, frozen, evidence)
    save(folder, result)
    summary((folder / "acceptance.md").read_text())
    output("allow", str(result["gates"]["deploy"]["allow"]).lower())
    output("plan_id", frozen["plan_id"])
    output("api_hash", frozen["identity"]["image_digest"].split(":")[1])
    output("challenge", challenge(frozen))
    output("report_hash", fingerprint(result))


def archive(folder, meta):
    data = read(folder / "acceptance.json")
    require(data["run"] == meta and fingerprint(data) == ENV["REPORT_HASH"], "归档内容与只读核验结果不符")
    scope = read(folder / "delivery.json")
    require(fingerprint(scope) == data["scope"], "归档范围错误")
    if ENV["PUBLISHED"] != "true":
        rel = draft(scope)
        paths = []
        for name in ("acceptance.json", "acceptance.md", "delivery.json", "plan.json"):
            dest = folder / f"{meta['run_id']}-{meta['attempt']}-{name}"
            dest.write_bytes((folder / name).read_bytes())
            paths.append(dest)
        upload(scope["version"], paths, rel["assets"])
        output("body_hash", digest(rel["body"]))
    require(data["gates"]["deploy"]["allow"], "验收存在必需缺口，已保留报告")


def approval(meta, expected):
    require(re.fullmatch(rf"qubar/{meta['run_id']}/{meta['attempt']}/[0-9a-f]{{16}}/accounts-v1", expected), "审核标识无效")
    reviews = api(f"actions/runs/{meta['run_id']}/approvals")
    relevant = [r for r in reviews if any(e["name"] == "product-acceptance" for e in r["environments"])
                and (r.get("comment") or "").strip() == expected]
    require(len(relevant) == 1 and relevant[0]["state"] == "approved" and relevant[0]["user"]["type"] == "User",
            "缺少本轮产品环境的人工验收记录")
    return digest(canonical([meta, relevant[0]["user"]["id"], expected]))


def material_hash(scope):
    """保留核对时间供查阅，仅比较内容、引用、关联关系及其他验收输入。"""
    sources = {name: {k: v for k, v in item.items() if k != "updated_at"}
               for name, item in scope["sources"].items()}
    return fingerprint(dict(scope, sources=sources))


def incomplete(folder, meta):
    """上游缺件时不读取任何测试输出，也不创建可用于正式发布的回执。"""
    rows = []
    path = folder / "delivery.json"
    if path.is_file():
        try:
            scope = read(path)
            if scope["sha"] == meta["sha"] and fingerprint(scope) == ENV["SCOPE_HASH"]:
                rows = [{"id": r["id"], "source": r["source"], "cases": r["cases"],
                         "result": "UNVERIFIED", "reason": "MISSING_RECEIPT", "evidence": []}
                        for r in scope["requirements"]]
        except (ValueError, OSError, KeyError, TypeError):
            pass
    incident = {"document_type": "incomplete", "schema_version": 1, "run": meta,
                "version": ENV["NEXT"], "previous": ENV["PREV"], "image_digest": ENV.get("DIGEST") or None,
                "pages_sha256": ENV.get("PAGES_HASH") or None, "scope_hash": ENV.get("SCOPE_HASH") or None,
                "result": "UNVERIFIED", "reason": "MISSING_OR_INVALID_EVIDENCE", "requirements": rows,
                "gates": {k: {"allow": False, "blocking": ["MISSING_OR_INVALID_EVIDENCE"]}
                          for k in ("deploy", "publish", "enable")}}
    lines = ["# UNVERIFIED · 未取得有效的本轮验收证据", "",
             f"版本 {incident['version']}，候选 {meta['sha']}，[运行与日志]({run_link(meta)})。",
             "全部门槛阻断。请核对采集、执行和附件下载步骤，修复后重新运行全部作业。",
             f"已核实来源的条款数 {len(rows)}。无法还原时不得推断没有需求。", ""]
    lines.extend(f"- {r['id']} · UNVERIFIED / MISSING_RECEIPT" for r in rows)
    write(folder / "incomplete/report.json", incident)
    write(folder / "incomplete/report.md", "\n".join(lines))
    summary("\n".join(lines))


def final(folder, meta):
    scope, frozen, evidence = checked(folder, meta)
    require(frozen["plan_id"] == ENV["PLAN_ID"] and ENV["DEPLOY_ATTEMPT"] == ENV["SMOKE_ATTEMPT"] ==
            ENV["ACCEPT_ATTEMPT"] == str(meta["attempt"]), "禁止复用其他轮次的通过结论")
    require(ENV["LIVE_IMAGE"] == "ghcr.io/l0sgai/qubar@" + frozen["identity"]["image_digest"], "实际镜像漂移")
    require(approval(meta, challenge(frozen)) == ENV["APPROVAL_HASH"], "人工回执变化")
    evidence.extend([receipt(frozen, "accounts", "OK", {"approved": True, "challenge": challenge(frozen),
                                                         "approval": ENV["APPROVAL_HASH"]}),
                     receipt(frozen, "smoke", "OK", {"api": True, "pages": True, "attempt": meta["attempt"]})])
    result = report(scope, frozen, evidence)
    require(result["gates"]["publish"]["allow"], "发布前必需项未满足")
    result["deployment"] = run_link(meta)
    result["activation"] = "未自动确认"
    save(folder, result)
    summary((folder / "acceptance.md").read_text())
    if ENV["PUBLISHED"] == "true":
        return
    rel = draft(scope)
    # 长时间等待验收时，任何相关需求、PR 说明或决策版本变化都需要重新审核。
    refreshed = collect(scope["previous"], meta["sha"], scope["operation_base"], scope["version"], Sources())
    require(material_hash(refreshed) == material_hash(scope), "候选需求来源在验收期间变化")
    require(digest(rel["body"]) == ENV["BODY_HASH"], "审核期间正文改变，请重新验收")
    require(formal(scope["previous"]) == scope["previous_sha"], "发布基线变化")
    tag = scope["version"]
    require(any(a["name"] == "pages.tar" and a["state"] == "uploaded" and
                a["digest"] == "sha256:" + frozen["identity"]["pages_sha256"] for a in rel["assets"]),
            "草稿中的 Pages 包已变化")
    with tempfile.TemporaryDirectory() as tmp:
        candidate = read(download(tag, "candidate.json", Path(tmp)))
        require(all(candidate.get(k) == frozen["identity"][k] for k in ("sha", "previous", "pages_sha256", "app", "web"))
                and candidate["image_digest"] == ENV["DIGEST"], "远端候选不符")
    write(folder / "release-notes.md", notes(scope, canonical(result["summary"]) + " · " + run_link(meta)))
    files = [folder / n for n in ("acceptance.json", "acceptance.md", "delivery.json", "release-notes.md", "evidence.json")]
    manifest = read(folder / "final-manifest.json")
    manifest["acceptance"] = {p.name: digest(p.read_bytes()) for p in files}
    write(folder / "manifest.json", manifest)
    # 只有前一轮确实由本工作流生成的最终附件才能在完整重跑时归档并替换。
    assets = rel["assets"]
    for path in files + [folder / "manifest.json"]:
        old = next((a for a in assets if a["name"] == path.name), None)
        if old and old["digest"] != "sha256:" + digest(path.read_bytes()):
            require(old["uploader"]["login"] == "github-actions[bot]" and old["state"] == "uploaded",
                    "保留非工作流附件，须人工检查")
            with tempfile.TemporaryDirectory() as tmp:
                remote = download(tag, path.name, Path(tmp))
                require(old["digest"] == "sha256:" + digest(remote.read_bytes()), "旧附件无法校验")
                copy = remote.rename(remote.with_name(f"superseded-{old['id']}-{path.name}"))
                upload(tag, [copy], assets)
            github("api", "--method", "DELETE", f"repos/{REPO}/releases/assets/{int(old['id'])}")
            assets.remove(old)
    upload(tag, files + [folder / "manifest.json"], assets)
    docker("buildx", "imagetools", "create", "--prefer-index=false", "-t", "ghcr.io/l0sgai/qubar:" + tag, ENV["LIVE_IMAGE"])
    fresh = draft(scope)
    require(fresh["id"] == rel["id"] and digest(fresh["body"]) == ENV["BODY_HASH"], "草稿已改变")
    # 不提交 body，绝不覆盖人工内容。网络响应丢失时只回读状态。
    try:
        api(f"releases/{rel['id']}", body={"draft": False, "make_latest": "true"}, method="PATCH")
    except (ValueError, subprocess.TimeoutExpired):
        pass
    published = api("releases/latest")
    require(published["id"] == rel["id"] and not published["draft"] and published["tag_name"] == tag
            and api("commits/" + tag)["sha"] == meta["sha"], "发布请求结果不确定，必须对账")


def append_once(meta, item):
    path = f"commits/{meta['sha']}/comments"
    key = f"<!-- qubar-operation:{meta['run_id']}:{meta['attempt']} -->"
    body = (f"{key}\n{item['version']} · {item['kind']} · {item['result']} · [本轮证据]({run_link(meta)})"
            f"\n\n```json\n{canonical(item)}\n```")

    def existing():
        rows = [r for r in api(path + "?per_page=100", pages=True) if r["user"]["login"] == "github-actions[bot]"
                and r["body"].startswith(key)]
        require(not rows or (len(rows) == 1 and rows[0]["body"].replace("\r\n", "\n") == body), "操作记录冲突")
        return bool(rows)

    if not existing():
        try:
            api(path, body={"body": body})
        except (ValueError, subprocess.TimeoutExpired):
            pass
        require(existing(), "操作记录待补录，不得重复部署")


def audit(folder, meta):
    # 不把 needs 中任意上游字符串或生产日志复制到公开评论。
    jobs = decode(ENV["JOBS"])
    states = {k: v["result"] for k, v in jobs.items()}
    changes = jobs["changes"].get("outputs", {})
    if changes.get("product") == "true" and changes.get("published") != "true":
        kind = "product"
    elif ENV.get("ROLLBACK") == "true":
        kind = "rollback"
    elif changes.get("published") == "true":
        kind = "redeploy"
    else:
        kinds = [k for k in ("infra", "db") if changes.get(k) == "true"]
        if ENV.get("CONFIG_CHANGE") == "true":
            kinds.append("config")
        if not kinds and states["changes"] == "success":
            return
        kind = "+".join(kinds) or "preflight"
    version = changes.get("product_base") or api("releases/latest")["tag_name"]
    if kind == "product" and states["github-release"] == "success":
        version = changes["next"]
    require(re.fullmatch(TAG, version), "无法归属版本")
    run = api(f"actions/runs/{meta['run_id']}/attempts/{meta['attempt']}")
    image = jobs["deploy"].get("outputs", {}).get("image", "")
    require(not image or re.fullmatch(r"ghcr\.io/l0sgai/qubar@sha256:" + DIGEST, image), "无法核对镜像")
    ok = not set(states.values()) & {"failure", "cancelled"} and states["deploy"] == "success"
    if kind in ("product", "redeploy"):
        ok = ok and states["accept"] == "success" and states["github-release"] == "success"
    issues = []
    if (folder / "delivery.json").exists():
        data = read(folder / "delivery.json")
        require(data["sha"] == meta["sha"], "操作范围错误")
        issues = [int(n) for n in data["changes"] if n.isdigit()]
    item = {**meta, "kind": kind, "version": version, "run": run_link(meta), "started": run["run_started_at"],
            "result": "success" if ok else "incomplete", "jobs": states, "image": image or None,
            "issues": issues, "plan": jobs["verify-acceptance"].get("outputs", {}).get("plan_id") or None,
            "previous": changes.get("product_base"), "candidate": changes.get("next"),
            "pages": jobs["stage"].get("outputs", {}).get("pages_hash") or None,
            "recovery": states.get("recover-pages"), "evidence": jobs["verify-acceptance"].get("outputs", {}).get("report_hash")}
    summary("```json\n" + canonical(item) + "\n```")
    append_once(meta, item)


if __name__ == "__main__":
    actions = {"collect": prepare, "fetch": stage_inputs, "exercise": run_tests, "check": check,
               "archive": archive, "final": final, "audit": audit, "incomplete": incomplete,
               "review": lambda _, m: output("approval_hash", approval(m, ENV["CHALLENGE"]))}
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=actions)
    args = parser.parse_args()
    actions[args.action](Path(ENV["RUNNER_TEMP"]) / "acceptance", run_meta())
