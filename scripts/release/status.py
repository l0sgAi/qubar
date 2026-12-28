"""进度维护者显式落盘，普通会话只读实时核对。"""
import argparse
import subprocess
from datetime import datetime, timezone
import re

from common import ROOT, URL, SHA, TAG, ancestor, api, block, canonical, decode, digest, github, read, require, resolve, write
from scope import linked, validate_fragment

PROJECT = ROOT / "docs/project"
SNAPSHOT = PROJECT / "snapshot.json"


def indexed():
    result = {}
    for path in sorted((PROJECT / "sprints").glob("*/*.md")):
        text = path.read_text()
        meta = block(text)
        sid = meta["id"]
        require(re.fullmatch(r"S-\d{4}-\d+(?:-\d+)?", sid) and sid not in result and
                path.name.startswith(sid + "-") and path.parent.name == sid[2:6], "Sprint ID 冲突")
        for heading in ("目标与范围", "关键决策与依据", "交付清单", "验收证据", "遗留风险与阻塞", "下一步", "归档与勘误"):
            require(re.search(r"^## " + heading + r"\n+[^#\s]", text, re.M), "缺少栏目 " + heading)
        require(meta["status"] in ("计划中", "进行中", "已结束", "已归档") and meta["owner"] and meta["deliveries"], "Sprint 字段缺失")
        start = datetime.fromisoformat(meta["start"])
        if meta["status"] in ("已归档", "已结束"):
            require(datetime.fromisoformat(meta["end"]) >= start, "日期错误")
        for row in meta["deliveries"]:
            require(type(row["issue"]) is int and isinstance(row["prs"], list) and
                    all(re.fullmatch(TAG, v) for v in row["versions"]), "交付数据错误")
        result[sid] = dict(meta, file=path.relative_to(PROJECT / "sprints").as_posix())
    return result


def events():
    result = {}
    for path in sorted((PROJECT / "events").glob("*/*.json")):
        item = read(path)
        require(item["id"] not in result and str(item["issue"]) == path.parent.name and
                item["state"] in ("已确认关闭", "试点", "已启用", "已停用", "撤销", "更正") and
                item["scope"] and item["feature"] and item["revision"] and item["owner"] and
                item["evidence"].startswith(URL + "/") and re.fullmatch(SHA, item["sha"]) and
                datetime.fromisoformat(item["observed_at"]).tzinfo, "无效启用或更正记录")
        result[item["id"]] = item
    return list(result.values())


def validate():
    sprints = indexed()
    seen = set()
    for path in (ROOT / "docs/releases/pending").glob("*.md"):
        item = validate_fragment(block(path.read_text()))
        require(path.stem == item["id"] and item["id"] not in seen and set(item["sprints"]) <= sprints.keys(), "片段引用冲突")
        require(all((ROOT / d).is_file() for d in item["contracts"]), "契约文件不存在")
        seen.add(item["id"])
    events()
    return sprints


def render_index(sprints):
    lines = ["# Sprint 索引", "", "由进度维护者从迭代文件生成。按目标建档，归档后仅追加勘误、证据和发布链接。",
             "维护规则见[项目入口](../STATUS.md)和[模板](../../templates/workflow/sprint.md)。", ""]
    for state in ("计划中", "进行中", "已结束", "已归档"):
        lines.append("## " + state)
        lines.append("")
        for sid, item in sorted(sprints.items()):
            if item["status"] == state:
                lines.append(f"- [{sid} · {item['goal']}]({item['file']}) · {item['start']} 至 {item['end'] or '进行中'}")
        lines.append("")
    return "\n".join(lines).rstrip() + "\n"


def project(data, sprints, activation):
    """按相互独立的事实维度合并，禁止用任务关闭时间代替发布或启用时间。"""
    rows = {}

    def row(n):
        return rows.setdefault(n, {"issue": n, "prs": [], "sprints": [], "versions": [], "operations": [],
                                   "work": "待复核", "delivery": "尚未确认", "activation": "尚未确认"})

    for sid, item in sprints.items():
        for d in item["deliveries"]:
            obj = row(d["issue"])
            obj["sprints"].append(sid)
            obj["prs"].extend(d["prs"])
            obj["versions"].extend(v for v in d["versions"] if v in data["versions"])
            if d.get("run"):
                obj["operations"].append(d["run"])
    for n in data["local"]:
        row(n)["work"] = "开发中"
    for pr in data["pulls"]:
        for n in pr["issues"]:
            obj = row(n)
            obj["prs"].append(pr["number"])
            if pr["work"] == "审查中" or obj["work"] != "审查中":
                obj["work"] = pr["work"]
            if pr.get("version"):
                obj["versions"].append(pr["version"])
            if pr["work"] == "已合入 develop" and not pr.get("included"):
                obj["delivery"] = "已合入未发布"
    for op in data.get("operations", []):
        for n in op["issues"]:
            row(n)["operations"].append(op["run_id"])
    for obj in rows.values():
        for key in ("prs", "sprints", "versions", "operations"):
            obj[key] = sorted(set(obj[key]))
        if obj["versions"] and obj["delivery"] != "已合入未发布":
            obj["delivery"] = "已正式发布"
    for d in data["drafts"]:
        for n in d["issues"]:
            row(n)["delivery"] = d["state"]
    for item in sprints.values():
        for d in item["deliveries"]:
            if d.get("run") and d.get("standalone") and set(row(d["issue"])["prs"]) <= set(d["prs"]):
                row(d["issue"])["delivery"] = "独立操作已完成，沿用 " + d["standalone"]
    for event in sorted(activation, key=lambda e: datetime.fromisoformat(e["observed_at"])):
        if event["environment"] != "production":
            continue
        obj = row(event["issue"])
        current = event["sha"] == data["live_sha"] and event["state"] not in ("撤销", "更正")
        obj["activation"] = (event["state"] + " · " + event["scope"]) if current else "待复核"
        obj["evidence"] = event["evidence"]
    return sorted(rows.values(), key=lambda r: r["issue"], reverse=True)


def compact(path, query):
    data = github("api", "--paginate", "repos/l0sgAi/qubar/" + path, "--jq", query)
    return [decode(line) for line in data.splitlines()]


def current():
    heads = {ref: api("commits/" + ref)["sha"] for ref in ("develop", "main")}
    require(all(resolve("origin/" + k) == v for k, v in heads.items()), "本地基线过期，请先 git fetch origin develop main --tags")
    releases = compact("releases?per_page=100", '.[]|{id,tag_name,draft,prerelease,target_commitish,assets:[.assets[]|{name,id,digest}]}')
    latest = api("releases/latest")["tag_name"]
    versions, verified = {}, {}
    for rel in releases:
        tag = rel["tag_name"]
        if not re.fullmatch(TAG, tag) or rel["draft"] or rel["prerelease"]:
            continue
        sha = resolve(tag)
        assets = {a["name"]: a for a in rel["assets"]}
        if "manifest.json" in assets:
            def download(name):
                asset = assets[name]
                data = github("api", "-H", "Accept: application/octet-stream", f"repos/l0sgAi/qubar/releases/assets/{asset['id']}")
                require(asset["digest"] == "sha256:" + digest(data), "Release 附件摘要不符")
                return decode(data)
            manifest = download("manifest.json")
            require(manifest["sha"] == sha, "正式版清单不符")
            if "delivery.json" in assets:
                delivery = download("delivery.json")
                require(delivery["sha"] == sha and delivery["version"] == tag, "版本归因不符")
                for entry in delivery["changes"].values():
                    if entry["issue"]:
                        verified.setdefault(tag, []).append(entry)
        elif tuple(map(int, tag[1:].split("."))) > (0, 9, 0):
            raise ValueError("版本缺少正式清单")
        versions[tag] = sha
    require(latest in versions, "Latest 与产品链不一致")
    visible = api("")["permissions"]["push"]
    drafts = []
    pulls = compact("pulls?state=all&per_page=100", '.[] | {number,merged_at,state,merge_commit_sha,body,base:.base.ref,head:.head.ref}')
    relevant = []
    for pr in pulls:
        if pr["base"] not in ("develop", "main"):
            continue
        numbers = linked(pr["body"] or "", pr["head"])
        if not numbers:
            continue
        sha = pr["merge_commit_sha"]
        if pr["state"] == "open":
            work = "审查中"
        elif not pr["merged_at"] or not sha or not ancestor(sha, heads[pr["base"]]):
            continue
        else:
            work = "已合入 develop" if pr["base"] == "develop" else "已合入 main"
        version = None
        if work != "审查中":
            version = next((v for v in reversed(versions) if ancestor(sha, versions[v])), None)
        if version and verified.get(version):
            numbers = [n for n in numbers if any(entry["issue"] == n for entry in verified[version])]
        if numbers:
            relevant.append({"number": pr["number"], "issues": numbers, "work": work, "version": version,
                             "included": bool(version), "merge": sha if pr["merged_at"] else None})
    for tag, entries in verified.items():
        for entry in entries:
            for n in entry["prs"]:
                relevant.append({"number": n, "issues": [entry["issue"]], "work": "已合入 develop",
                                 "included": True, "version": tag})
    for rel in releases:
        if not rel["draft"] or not re.fullmatch(TAG, rel["tag_name"]):
            continue
        sha = rel["target_commitish"]
        require(re.fullmatch(SHA, sha), "草稿目标不是完整 SHA")
        runs = api("actions/workflows/release.yml/runs?branch=main&head_sha=" + sha)["workflow_runs"]
        run = runs[0] if runs else {}
        jobs = api(f"actions/runs/{run['id']}/jobs?per_page=100")["jobs"] if run else []
        states = {job["name"]: job["conclusion"] or job["status"] for job in jobs}
        state = "草稿，待核对部署"
        if states.get("deploy") == "success":
            state = "已部署待验收" if states.get("accept") == "waiting" else "已部署，待核实验收或恢复"
        draft_issues = {n for pr in relevant if pr.get("merge") and not pr["included"] and ancestor(pr["merge"], sha)
                        for n in pr["issues"]}
        drafts.append({"version": rel["tag_name"], "sha": sha, "state": state, "run": run.get("id"),
                       "issues": sorted(draft_issues), "attempt": run.get("run_attempt")})
    local = compact("issues?state=open&per_page=100", '.[] | select(.pull_request==null and any(.labels[]; .name=="agent:local" or .name=="agent:wip")) | .number')
    ops = []
    comments = compact("comments?per_page=100", '.[] | select(.user.login=="github-actions[bot]" and (.body|startswith("<!-- qubar-operation:"))) | {body,commit_id}')
    for c in comments:
        op = block(c["body"])
        require(op["sha"] == c["commit_id"] and op["version"] in versions, "操作记录需复核")
        ops.append({k: op[k] for k in ("issues", "run_id", "version", "kind", "result", "sha", "attempt")})
    require(all(api("commits/" + k)["sha"] == v for k, v in heads.items()), "查询中分支发生变化")
    ops.sort(key=lambda o: (o["run_id"], o["attempt"]), reverse=True)
    actual = next((o["sha"] for o in ops if o["result"] == "success" and o["kind"] == "product"), None)
    if ops and (ops[0]["kind"] != "product" or ops[0]["result"] != "success"):
        actual = None
    return {**heads, "versions": versions, "latest": latest, "drafts": drafts, "visible": visible, "pulls": relevant,
            "local": sorted(local), "live_sha": actual, "operations": ops}


def render(data, sprints, activation, filters=None):
    rows = project(data, sprints, activation)
    tag = data["latest"]
    lines = ["# 项目进度", "", f"核对时间 **{data['as_of']}** · [最新正式版 {tag}]({URL}/releases/tag/{tag})",
             "", "来源包括 GitHub Release、部署运行、PR 合入历史、Sprint 和经审查的启用记录。"
             "快照可能过期，交接前先 `git fetch origin develop main --tags`，再运行 `python3 scripts/release/status.py --live`。",
             f"基线 [develop]({URL}/commit/{data['develop']}) · [main]({URL}/commit/{data['main']}) · "
             "[Sprint 索引](sprints/README.md) · [更新规则](../releases/README.md)", "", "## 候选、阻塞与下一步", ""]
    if not data["visible"]:
        lines.append("- 无法核对草稿，需由有权限的发布负责人复核。")
    for d in data["drafts"]:
        lines.append(f"- [{d['version']} · {d['sha'][:10]}]({URL}/actions/runs/{d['run']}) {d['state']}。"
                     "发布负责人核对本轮回执、恢复点和账号验收后再推进。")
    if not data["drafts"] and data["visible"]:
        lines.append("- 没有产品草稿。下一步由发布负责人核对未发布范围。")
    if filters:
        rows = [r for r in rows if (not filters.issue or filters.issue == r["issue"]) and
                (not filters.sprint or filters.sprint in r["sprints"]) and (not filters.version or filters.version in r["versions"])]
    for name, group in [("开发与审查", lambda r: r["work"] in ("开发中", "审查中")),
                        ("已合入未发布", lambda r: r["delivery"] == "已合入未发布"),
                        ("已发布未启用或启用未知", lambda r: r["versions"] and not r["activation"].startswith("已启用")),
                        ("其他交付与历史证据", lambda r: True)]:
        selected = [r for r in rows if group(r)]
        rows = [r for r in rows if not group(r)]
        lines.extend(["", "## " + name, "", "| 需求与 PR | 进度 | 版本与部署 | 启用 |", "|---|---|---|---|"])
        for row in selected:
            n = row["issue"]
            prs = " ".join(f"[#{i}]({URL}/pull/{i})" for i in row["prs"])
            versions = " ".join(f"[{v}]({URL}/releases/tag/{v})" for v in row["versions"])
            runs = " ".join(f"[运行]({URL}/actions/runs/{i})" for i in row["operations"])
            lines.append(f"| [#{n}]({URL}/issues/{n}) · {prs} | {row['work']} | {row['delivery']} {versions} {runs} | {row['activation']} |")
    for op in data.get("operations", []):
        if not filters or not filters.version or filters.version == op["version"]:
            lines.append(f"- [{op['version']} {op['kind']}]({URL}/actions/runs/{op['run_id']}/attempts/{op['attempt']}) {op['result']}")
    lines.extend(["", "历史版本无逐条清单时只表示该提交在标签历史中，功能是否保留及启用仍需复核。"
                  "维护者在归档、交接、发布和回退后更新快照。开发者只更新独立需求片段。"])
    return "\n".join(lines) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for arg in ("live", "snapshot", "json", "check"):
        parser.add_argument("--" + arg, action="store_true")
    parser.add_argument("--issue", type=int)
    parser.add_argument("--sprint")
    parser.add_argument("--version")
    opts = parser.parse_args()
    sprints = validate()
    index, page = PROJECT / "sprints/README.md", PROJECT / "STATUS.md"
    if opts.snapshot:
        data = current()
        data.update(sprints=sprints, events=events())
        require(data["visible"], "不能用部分数据覆盖快照")
        data["as_of"] = datetime.now(timezone.utc).isoformat(timespec="seconds")
        body = render(data, sprints, events())
        write(SNAPSHOT, data)
        write(index, render_index(sprints))
        write(page, body)
        return
    data = read(SNAPSHOT)
    if opts.check:
        # 仅核验冻结输入的确定性。否则每份独立 Sprint / 启停 PR 都要争写同一份快照。
        require(page.read_text() == render(data, data["sprints"], data["events"]) and
                index.read_text() == render_index(data["sprints"]),
                "快照或索引不同步，请进度维护者重新生成")
        return
    warnings = []
    if sprints != data["sprints"] or events() != data["events"]:
        warnings.append("仓库事实已更新，快照待刷新")
    if (datetime.now(timezone.utc) - datetime.fromisoformat(data["as_of"])).total_seconds() > 86400:
        warnings.append("快照超过 24 小时")
    if opts.live:
        try:
            live = current()
            if canonical(live) != canonical({k: v for k, v in data.items() if k not in ("as_of", "sprints", "events")}):
                warnings.append("GitHub 与快照有差异")
            data = dict(live, as_of=datetime.now(timezone.utc).isoformat(timespec="seconds"))
        except (ValueError, OSError, KeyError, RuntimeError, subprocess.SubprocessError):
            warnings.append("无法完整核实 GitHub，仅显示原快照")
    if "sprints" in data:
        sprints = data["sprints"]
    records = data["events"] if "events" in data else events()
    if opts.json:
        rows = [r for r in project(data, sprints, records) if (not opts.issue or r["issue"] == opts.issue)
                and (not opts.version or opts.version in r["versions"]) and (not opts.sprint or opts.sprint in r["sprints"])]
        print(canonical({"warnings": warnings, "rows": rows, **{k: data[k] for k in ("as_of", "latest", "drafts", "operations")}}))
    else:
        for warning in warnings:
            print("需复核 ·", warning)
        print(render(data, sprints, records, opts))


if __name__ == "__main__":
    main()
