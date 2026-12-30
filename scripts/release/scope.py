"""按两个基线还原发布范围。远端正文从不作为命令、放行规则或日志。"""
import re
from pathlib import PurePosixPath
import subprocess

from common import HERE, ROOT, URL, SHA, TAG, ancestor, api, block, digest, git, read, require, resolve, safe

FRONTEND = "b8f551dc60f23a26835412fbd6a6008bab23d54a"
FIELDS = ("impact", "config", "defaults", "migrations", "compatibility", "manual_steps",
          "risks", "rollback", "verification", "activation")
TYPES = ("新增", "修复", "移除", "性能", "兼容", "配置", "迁移", "基础设施", "流程")
COMPONENTS = {"api", "web", "db", "infra", "workflow", "docs"}
DECISIONS = HERE / "policy" / "bindings.json"


def clean(text, keep_inline=False):
    text = re.sub(r"<!--.*?(?:-->|\Z)", "", text, flags=re.S)
    text = re.sub(r"(?ms)^ {0,3}(`{3,}|~{3,})[^\n]*\n.*?(?:^ {0,3}\1\s*$|\Z)", "", text)
    return text if keep_inline else re.sub(r"`[^`\n]+`|^ {4}.*$|^>.*$", "", text, flags=re.M)


def linked(body, branch=""):
    matches = re.findall(r"(?i)\b(?:close[sd]?|fix(?:es|ed)?|resolve[sd]?)\s*:?\s+(?:l0sgAi/qubar)?#([1-9]\d*)\b", clean(body))
    matches += re.findall(r"^(?:agent|fix)/([1-9]\d*)-", branch)
    return sorted({int(n) for n in matches})


def clauses(body):
    # 只在同级或更高层标题处结束，分组标题不进入条款摘要。
    text = clean(body, keep_inline=True)
    heading = re.search(r"(?im)^(#{1,3})[ \t]+(?:验收标准|acceptance criteria)[ \t\r]*$", text)
    if not heading:
        return []
    section = re.split(r"(?m)^#{1,%d}[ \t]+" % len(heading[1]), text[heading.end():], maxsplit=1)[0]
    rows = re.split(r"(?m)^(?:[-*] (?:\[[ xX]\] )?|\d+[.)] )", section)
    terms = [" ".join(re.split(r"(?m)^#{1,6}[ \t]+", item)[0].split()) for item in rows[1:]]
    return [term for term in terms if term]


def reviewed_dependency(pr, members, changed):
    """历史依赖没有关闭关系。只认受审清单中的原始合并、作者、提交与净变更范围。"""
    item = read(HERE / "policy/dependencies.json").get(str(pr["number"]))
    if not item:
        return None
    base, head = pr["base"], pr["head"]
    require(pr.get("merged_at") and base["ref"] == "develop" and
            all((branch.get("repo") or {}).get("full_name") == "l0sgAi/qubar" for branch in (base, head)) and
            pr.get("user", {}).get("login") == "dependabot[bot]" and
            (pr["merge_commit_sha"], head["sha"]) == (item["merge"], item["head"]) and
            all(sha in item["commits"] and changed[sha] <= set(item["paths"]) for sha in members),
            "历史依赖归属与已审核记录不符")
    return item["issue"]


def validate_fragment(obj):
    require(obj["schema"] == 1 and re.fullmatch(r"\d+-[a-z0-9-]+", obj["id"]), "片段 ID 错误")
    require(obj["type"] in TYPES and obj["components"] and set(obj["components"]) <= COMPONENTS, "变更类别错误")
    require(obj["issues"] and all(type(n) is int and n > 0 for n in obj["issues"]), "缺 Issue")
    require(all(re.fullmatch(r"S-\d{4}-\d+(?:-\d+)?", n) for n in obj["sprints"]), "Sprint ID 错误")
    for key in FIELDS:
        require(safe(obj[key]).strip(), "缺少说明 " + key)
    for name in obj["contracts"]:
        require(re.fullmatch(r"docs/[\w./-]+\.md", name) and ".." not in name, "契约路径非法")
    return obj


def diff(a, b, repo):
    return set(filter(None, git("diff", "--no-renames", "--name-only", "-z", a, b, "--", repo=repo).split("\0")))


def commits(prev, head, repo):
    args = ["rev-list", "--reverse", "--topo-order", "--parents", head, "^" + prev]
    if subprocess.run(["git", "cat-file", "-e", FRONTEND], cwd=repo, stderr=subprocess.DEVNULL).returncode == 0:
        args.append("^" + FRONTEND)
    return [line.split() for line in git(*args, repo=repo).splitlines()]


def git_files(head, folder, repo):
    return git("ls-tree", "-r", "--name-only", head, "--", folder, repo=repo).splitlines()


class Sources:
    """夹具与线上采集使用相同的解析器。首轮冻结正文摘要，历史缺口显式保留。"""

    def __init__(self, fixture=None):
        self.fixture = fixture
        self.cache = {}

    def get(self, path, many=False):
        if path not in self.cache:
            if self.fixture is not None:
                value = self.fixture.get(path, [] if many else None)
            else:
                value = api(path + ("?per_page=100" if many else ""), pages=many)
            self.cache[path] = value
        return self.cache[path]

    def pulls(self, sha, subject=""):
        # 合入默认分支后 commits API 有时只返回外层发布 PR。合并标题仅用于定位，必须复核 SHA。
        candidates = self.get(f"commits/{sha}/pulls", True)
        match = re.match(r"^Merge pull request #([1-9]\d*) from ", subject)
        if match and not any(p["number"] == int(match[1]) for p in candidates):
            other = self.get("pulls/" + match[1])
            if other:
                candidates = [*candidates, other]
        return [p for p in candidates
                if p.get("merged_at") and p.get("merge_commit_sha") == sha
                and (p.get("base", {}).get("repo") or {}).get("full_name") == "l0sgAi/qubar"]


def trace_item(kind, number, data, url):
    body = data.get("body") or ""
    return {"id": f"{kind}/{number}", "url": url, "updated_at": data.get("updated_at"),
            "sha256": digest(body), "length": len(body)}


def collect(previous, head, base, version, source, repo=ROOT):
    require(re.fullmatch(TAG, previous) and re.fullmatch(TAG, version), "版本号无效")
    p, h, b = (resolve(ref, repo) for ref in (previous, head, base))
    require(ancestor(p, h, repo) and ancestor(b, h, repo), "基线不在候选历史中")
    net, ops = diff(p, h, repo), diff(b, h, repo)
    rows = commits(p, h, repo)
    # 撤回又重新引入的提交从新到旧计算，不能把标题中随意出现的编号当作交付。
    out, sources, gaps, ignored, withdrawn = {}, {}, set(), set(), []
    changed = {}
    for sha, *parents in reversed(rows):
        if sha in ignored or not parents:
            continue
        changes = diff(parents[0], sha, repo)
        original = re.search(r"(?m)^This reverts commit ([a-f0-9]{40})[.,]", git("show", "-s", "--format=%B", sha, repo=repo))
        if original:
            old = original[1]
            if ancestor(old, parents[0], repo) and not ancestor(old, p, repo):
                before = git("rev-parse", old + "^1", repo=repo)
                if changes == diff(before, old, repo) and not (changes & diff(before, sha, repo)):
                    ignored.update((sha, old))
                    withdrawn.append({"commit": old, "revert": sha})
                    continue
                gaps.add("PARTIAL_REVERT:" + sha)
        touched = changes & net
        if not touched:
            continue
        if len(parents) == 1:
            changed[sha] = touched
        elif len(parents) > 1:
            # 仅父分支都未提供的内容可能是冲突解决引入的独立改动。
            unique = touched.intersection(*(diff(parent, sha, repo) for parent in parents[1:]))
            if unique:
                changed[sha] = unique
        if original and ancestor(original[1], p, repo):
            withdrawn.append({"previous_commit": original[1], "revert": sha})

    fragments, paths = {}, {}
    for name in git_files(h, "docs/releases/pending", repo):
        if name.endswith(".md"):
            item = validate_fragment(block(git("show", h + ":" + name, repo=repo)))
            require(item["id"] not in fragments, "片段重复")
            fragments[item["id"]] = item
            paths[name] = item["issues"]
    sprint_map = {}
    for path in git_files(h, "docs/project/sprints", repo):
        if path.endswith(".md") and not path.endswith("README.md"):
            sprint = block(git("show", h + ":" + path, repo=repo))
            for row in sprint["deliveries"]:
                sprint_map.setdefault(row["issue"], []).append(sprint["id"])
    assigned = set()
    for sha, *parents in reversed(rows):
        if sha in ignored or not parents:
            continue
        merge = len(parents) > 1
        if not merge and sha not in changed:
            continue
        included = {sha} if not merge else set(git("rev-list", *parents[1:], "^" + parents[0], repo=repo).splitlines()) | {sha}
        members = sorted(included & changed.keys())
        if not members:
            continue
        prs = source.pulls(sha, git("show", "-s", "--format=%s", sha, repo=repo)) if merge or sha not in assigned else []
        for pr in prs:
            n = int(pr["number"])
            body = pr.get("body") or ""
            numbers = linked(body, pr["head"]["ref"])
            record = trace_item("pr", n, pr, f"{URL}/pull/{n}")
            record.update(merge=sha, head=pr["head"]["sha"], role="发布" if pr["base"]["ref"] == "main" else "实现")
            sources[record["id"]] = record
            # 明确列出补录依据，保留原始 PR 与提交，不改写原 PR 的关闭关系。
            dependency = reviewed_dependency(pr, members, changed)
            if dependency:
                require(not numbers or numbers == [dependency], "历史依赖关闭关系已改变")
                numbers = [dependency]
                record["role"] = "历史依赖复核"
            # 未登记的 PR 仍须明确关联。
            if not numbers:
                continue
            for number in numbers:
                key = str(number)
                item = out.setdefault(key, {"issue": number, "prs": set(), "commits": set()})
                item["prs"].add(n)
                item["commits"].update(members)
            assigned.update(members)
            if pr["base"]["ref"] == "main":
                # 发布分支可能重放了实现提交。验证关联 PR 在 develop 合入，且最终树一致。
                for ref in sorted(set(re.findall(r"(?<![\w/])#([1-9]\d*)\b", clean(body))))[:30]:
                    if int(ref) in numbers or int(ref) == n:
                        continue
                    candidate = source.get("issues/" + ref)
                    if not candidate or "pull_request" not in candidate:
                        continue
                    impl = source.get("pulls/" + ref)
                    if not impl or not impl.get("merged_at") or impl["base"]["ref"] != "develop":
                        continue
                    same = set(linked(impl.get("body") or "", impl["head"]["ref"])) & set(numbers)
                    merge_sha = impl["merge_commit_sha"]
                    if same and re.fullmatch(SHA, merge_sha) and git("rev-parse", merge_sha + "^{tree}", repo=repo) == git("rev-parse", sha + "^{tree}", repo=repo):
                        for number in same:
                            out[str(number)]["prs"].add(int(ref))
                        linked_pr = trace_item("pr", int(ref), impl, f"{URL}/pull/{ref}")
                        linked_pr.update(merge=merge_sha, head=impl["head"]["sha"], role="实现（等价树）")
                        sources[linked_pr["id"]] = linked_pr
    for sha, files in changed.items():
        for name in files & paths.keys():
            for number in paths[name]:
                item = out.setdefault(str(number), {"issue": number, "prs": set(), "commits": set()})
                item["commits"].add(sha)
                assigned.add(sha)
        if sha not in assigned:
            out["unlinked:" + sha] = {"issue": None, "prs": set(), "commits": {sha}}
    bindings = read(DECISIONS)
    requirements, docs = [], {f for f in net if f.startswith(("docs/api/", "docs/design/")) or f.endswith("frontend-api.md")}
    for key, item in sorted(out.items()):
        number = item["issue"]
        files = set().union(*(changed[c] for c in item["commits"]))
        item.update(prs=sorted(item["prs"]), commits=sorted(item["commits"]), paths=sorted(files),
                    prior_ops=sorted(files - ops), fragments=[], sprints=[])
        for fid, frag in fragments.items():
            if number in frag["issues"]:
                item["fragments"].append(fid)
                item["sprints"] += frag["sprints"]
                docs.update(frag["contracts"])
        item["sprints"] = sorted(set(item["sprints"] + sprint_map.get(number, [])))
        if not item["fragments"]:
            item["missing"] = "缺变更说明，请补录"
        product = any(not f.startswith(("docs/", ".github/", "scripts/")) or f.startswith("docs/api/") for f in files)
        if not number:
            if product:
                gaps.add("UNLINKED:" + key)
            continue
        issue = source.get(f"issues/{number}")
        if not issue or "pull_request" in issue:
            gaps.add("MISSING_ISSUE:" + key)
            continue
        record = trace_item("issue", number, issue, f"{URL}/issues/{number}")
        sources[record["id"]] = record
        body = issue.get("body") or ""
        related = [body]
        for comment in source.get(f"issues/{number}/comments", True):
            cid = int(comment["id"])
            rec = trace_item("comment", cid, comment, f"{URL}/issues/{number}#issuecomment-{cid}")
            sources[rec["id"]] = rec
            related.append(comment.get("body") or "")
        for n in item["prs"]:
            pr = source.get(f"pulls/{n}") or {}
            info = pr.get("body") or ""
            related.append(info)
            sources[f"pr/{n}"]["verification_sha256"] = digest(info.partition("## 验证")[2])
        if number == 383 and sources.get("pr/384", {}).get("verification_sha256") != (
                "74355993a6a58f9a917f9430033ee096e537ac16bd5929364d4e1069dda690d2"):
            gaps.add("UNVERIFIED_CI_MEASUREMENTS:383")
        # #424 第四条的历史样本来自 #426 对 #420 的本地走查。只认原实现和受审验证段，
        # 后续编辑或关联丢失必须重新复核。此记录不能证明线上工作流已触发。
        if number == 424:
            review = sources.get("pr/426", {})
            if (426 not in item["prs"] or review.get("role") != "实现" or
                    review.get("merge") != "7863fed032f0f91ed65337d279c20bce8609a53b" or
                    review.get("head") != "954ceaba663594b3e4f5309ead13c66387c99b46" or
                    review.get("verification_sha256") != "f0ffdf7b09ff51fb0e00057fe2e2d1790d7ffb836cf304426e4a323af2337ff1"):
                gaps.add("UNVERIFIED_ISSUE_REVIEW:424")
        for text in related:
            docs.update(re.findall(r"(?<![\w.])(docs/[\w/-]+(?:\.[\w-]+)*\.md)\b", text))
        terms = clauses(body)
        if not terms:
            gaps.add("MISSING_CRITERIA:" + key)
        for i, term in enumerate(terms, 1):
            chash = digest(term)
            binding = bindings.get(key, {}).get(chash, {})
            req = {"id": f"{key}/{i}", "source": record["id"], "sha256": chash,
                   "expected": safe(binding.get("expected", "见原始条款，待审核映射")),
                   "cases": binding.get("cases", []), "phase": binding.get("phase", "deploy"),
                   "performance": bool(re.search(r"性能|吞吐|p9[059]|延迟|负载|压测", term, re.I))}
            requirements.append(req)
    tracked_docs = set(git_files(h, "docs", repo))
    for name in sorted(docs):
        if name not in tracked_docs or ".." in PurePosixPath(name).parts:
            gaps.add("MISSING_DOC:" + digest(name)[:12])
            continue
        obj = git("rev-parse", h + ":" + name, repo=repo)
        if int(git("cat-file", "-s", obj, repo=repo)) > 8_000_000:
            gaps.add("DOCUMENT_TOO_LARGE:" + obj)
            continue
        blob = subprocess.check_output(["git", "cat-file", "blob", obj], cwd=repo, timeout=30)
        sources[name] = {"id": name, "sha256": digest(blob), "url": f"{URL}/blob/{h}/{name}",
                         "blob": obj}
    used = {fid for item in out.values() for fid in item["fragments"]}
    missing = net - set().union(*(set(v["paths"]) for v in out.values()))
    if missing:
        gaps.add("UNATTRIBUTED_PATHS")
        out["merge:" + h] = {"issue": None, "prs": [], "commits": [h], "paths": sorted(missing),
                            "prior_ops": sorted(missing - ops), "fragments": [], "sprints": [], "missing": "合并差异待核实"}
    return {"schema": 1, "version": version, "previous": previous, "previous_sha": p, "sha": h,
            "tree": git("rev-parse", h + "^{tree}", repo=repo), "operation_base": b,
            "paths": sorted(net), "operations": sorted(ops), "withdrawn": withdrawn, "changes": out,
            "sources": sources, "requirements": requirements, "gaps": sorted(gaps),
            "fragments": {k: fragments[k] for k in sorted(used)}}


def notes(scope, summary=None):
    prev, version, sha = (scope[k] for k in ("previous", "version", "sha"))
    lines = [f"## {version} · 产品变更", f"上版 [{prev}]({URL}/releases/tag/{prev}) · "
             f"[完整差异]({URL}/compare/{prev}...{sha}) · [`{sha}`]({URL}/commit/{sha})"]
    items = dict(sorted(scope["changes"].items()))
    for title, fields in [(k, ["impact"]) for k in TYPES] + [
            ("配置、默认开关与迁移", ["config", "defaults", "migrations"]),
            ("兼容性与人工操作", ["compatibility", "manual_steps", "activation"]),
            ("验收范围", ["verification"]), ("已知限制", ["risks"]), ("回退办法", ["rollback"])]:
        group = []
        for key, item in items.items():
            for fid in item["fragments"]:
                frag = scope["fragments"][fid]
                if fields == ["impact"] and title != frag["type"]:
                    continue
                refs = " ".join([f"#{key}", *(f"PR #{n}" for n in item["prs"]), *item["sprints"]])
                group.append("- " + refs + " · " + "。".join(frag[f] for f in fields))
        if group:
            lines.extend(["### " + title, *group])
    lines.append("### 需求与交付")
    for key, item in items.items():
        if item.get("issue"):
            refs = " ".join(f"[PR #{n}]({URL}/pull/{n})" for n in item["prs"])
            lines.append(f"- [#{key}]({URL}/issues/{key}) {refs} {' '.join(item['sprints'])}")
    lines.append("### 缺失说明、前序操作与撤回")
    for key, item in items.items():
        if item.get("missing") or item["prior_ops"]:
            previous = "含前序已纳入文件，实际下发见操作记录" if item["prior_ops"] else ""
            lines.append(f"- {key} {' '.join('#'+str(n) for n in item['prs'])} {item.get('missing','')} {previous}")
    lines.extend(f"- 撤回提交 {row['revert']}" for row in scope["withdrawn"])
    base = f"{URL}/releases/download/{version}"
    lines.extend(["### 验收摘要与恢复点", summary or "逐条执行隔离验收，正式版还须通过安全冒烟和人工账号验收。候选结果见本轮附件。",
                  " · ".join(f"[{f}]({base}/{f})" for f in ("acceptance.md", "acceptance.json", "delivery.json",
                                                            "candidate.json", "manifest.json", "release-notes.md")),
                  f"[部署与运维记录]({URL}/actions/workflows/release.yml) · 回退前核实上一版清单与迁移兼容性。"])
    body = "\n\n".join(lines) + "\n"
    if len(body.encode()) > 100000:
        body = "\n\n".join([*lines[:2], "条目较多，分组清单及缺失项见 delivery.json 和验收报告。", *lines[-4:]]) + "\n"
    return body
