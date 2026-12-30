"""核对候选树内的受审材料，不连接生产、制品仓库或搜索服务。"""
import ast
import hashlib
import json
from pathlib import Path
import re
import subprocess
import tarfile
import unittest


def read(name):
    return Path(name).read_text(encoding="utf-8")


def workflow(name):
    return read(f".github/workflows/{name}.yml")


def job(source, name):
    return re.search(rf"(?ms)^  {name}:\n(.*?)(?=^  [\w-]+:|\Z)", source)[1]


class IaC(unittest.TestCase):
    def test_offline_inputs(self):
        root = Path("deploy/iac")
        locked = {}
        for line in read(root / "requirements.lock").splitlines():
            package, digest = line.split(" --hash=sha256:")
            name, version = package.split("==")
            locked[re.sub(r"[-.]", "_", name.lower()) + "==" + version] = digest
        self.assertEqual(len(locked), 29)
        for entry in read(root / "requirements.in").splitlines():
            self.assertIn(entry.replace("-", "_").lower(), locked)
        wheels = {}
        for line in read(root / "wheels.sha256").splitlines():
            expected, url = line.split()
            self.assertRegex(url, r"^https://files\.pythonhosted\.org/packages/[\w./-]+\.whl$")
            path = root / "offline" / Path(url).name
            name, version, _ = path.name.split("-", 2)
            self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(), expected, name)
            wheels[f"{name.lower()}=={version}"] = expected
        self.assertEqual(wheels, locked)
        digest, origin = read(root / "posix.sha256").split()
        self.assertRegex(origin, r"^https://codeload\.github\.com/ansible-collections/ansible\.posix/tar\.gz/[0-9a-f]{40}$")
        archive = root / "offline" / Path(origin).name
        self.assertEqual(hashlib.sha256(archive.read_bytes()).hexdigest(), digest)
        with tarfile.open(archive, "r:gz") as tar:
            manifest, = (m for m in tar if re.fullmatch(r"[^/]+/galaxy.yml", m.name) and m.isfile())
            galaxy = tar.extractfile(manifest).read().decode()
        self.assertRegex(galaxy, r"(?m)^dependencies: \{\}$")
        self.assertRegex(galaxy, r"(?m)^version: 2\.2\.2$")
        self.assertEqual(read("deploy/ansible/requirements.yml").split(),
                         ["collections:", "-", "name:", "ansible.posix", "version:", '"2.2.2"'])
        for path in Path("deploy/ansible").rglob("*"):
            if path.suffix in (".yml", ".yaml", ".j2"):
                self.assertNotIn("community.general", read(path), path)
        for path in ("deploy/ansible/roles/base/tasks/main.yml", "deploy/iac/posix-test.yml"):
            self.assertCountEqual(re.findall(r"(?m)^\s+ansible\.posix\.(\w+):", read(path)),
                                  ["sysctl", "mount", "authorized_key"])

    def test_pinned_tools_and_checks(self):
        dockerfile = read("deploy/iac/Dockerfile")
        images = re.findall(r"(?m)^FROM (\S+:\S+) AS ", dockerfile)
        self.assertEqual(len(images), 2)
        for image in images:
            self.assertRegex(image, r"@sha256:[0-9a-f]{64}$")
        self.assertTrue(images[0].startswith("python:3.13.18-"))
        self.assertIn("--no-index --require-hashes", read("deploy/iac/install.sh"))
        self.assertIn("install --offline --no-deps", read("deploy/iac/install.sh"))
        assets = [line.split() for line in read("deploy/iac/assets.sha256").splitlines()]
        for digest, source in assets:
            self.assertRegex(digest, r"^[a-f0-9]{64}$")
            self.assertRegex(source, r"^https://(github\.com|releases\.hashicorp\.com)/")
        checksum, url = next(item for item in assets if "terraform-provider-cloudflare" in item[1])
        version = re.search(r"cloudflare_([\d.]+)_linux_amd64.zip$", url)[1]
        for name in ("bootstrap", "prod"):
            lock = read(f"deploy/terraform/{name}/.terraform.lock.hcl")
            self.assertIn('"zh:' + checksum + '"', lock)
            self.assertEqual(re.search(r'version\s*=\s*"([^"]+)"', lock)[1], version)
        mirror = read("deploy/iac/terraform.rc")
        self.assertIn("filesystem_mirror", mirror)
        self.assertNotIn("direct", mirror)
        checks = read("deploy/iac/check.sh")
        for step in ("--syntax-check", "ansible-lint --offline", "terraform fmt -check", "in bootstrap prod;",
                     "init -backend=false -input=false -lockfile=readonly", '" validate', "shellcheck deploy/scripts/"):
            self.assertIn(step, checks)
        self.assertEqual(checks.count("config -q"), 2)
        self.assertIn('"--network=none"', read("deploy/iac/toolchain.py"))

    def test_preflight_and_publish_boundaries(self):
        release = workflow("release")
        for stage, flag in ((job(workflow("ci"), "run-iac"), "--probe"), (job(release, "changes"), "--handoff")):
            self.assertIn("deploy/iac/toolchain.py " + flag, stage)
            self.assertIn("iac/preflight.json", stage)
        for name in ("infra", "migrate", "deploy"):
            stage = job(release, name)
            self.assertIn("needs: [changes,", stage)
            self.assertIn("uses: ./.github/actions/prod-access", stage)
            for field in ("iac_sha", "iac_identity"):
                self.assertIn("needs.changes.outputs." + field, stage)
        access = read(".github/actions/prod-access/action.yml").partition("steps:")[2]
        self.assertLess(access.index("deploy/iac/handoff.py"), access.index("terraform apply"))
        publish = workflow("iac-toolchain")
        self.assertNotRegex(publish, r"(?m)^\s+(?:pull_request(?:_target)?|push):")
        self.assertIn("workflow_dispatch:", publish)
        self.assertIn('default: false', publish)
        self.assertIn("inputs.publish && github.ref == 'refs/heads/main'", job(publish, "publish"))
        self.assertIn("environment: iac-publish", job(publish, "publish"))
        self.assertNotIn("secrets.", job(publish, "build"))
        guide = read("docs/ops/iac-toolchain.md")
        names = re.findall(r"(?m)^\| (IAC_\w+) \| (Secret|Variable) \|", guide)
        self.assertEqual(len(names), 6)
        for key, kind in names:
            self.assertIn(("secrets." if kind == "Secret" else "vars.") + key, job(publish, "publish"))
        for section in ("previous.json", "rollback_from", "双源不可用", "独立 R2 桶", "过期后", "只读 GHCR"):
            self.assertIn(section, guide)
        report = read("docs/ops/iac-392-acceptance.md")
        for evidence in ("首次 changed=3，重复 changed=0", "Galaxy 实际返回 503", "PyPI 连接被拒",
                         "损坏归档在首步阻断", "回环 Registry", "1 条 CRITICAL", "发布前须用新库复扫"):
            self.assertIn(evidence, report)
        self.assertIn("首次发布和切换 | MANUAL_REQUIRED", report)
        self.assertIn("真实生产与远程容灾 | UNVERIFIED", report)


class Agent(unittest.TestCase):
    def test_delegation_and_templates(self):
        instructions = read("CLAUDE.md")
        self.assertEqual(read("AGENTS.md"), instructions)
        for source in (instructions, read(".agents/skills/qubar-skill/SKILL.md"), read(".github/ISSUE_TEMPLATE/task.yml")):
            for term in ("一个完整需求、一个 issue、一个 PR", "不按行数拆单", "独立交付验收", "独立发布回滚"):
                self.assertIn(term, source)
        for term in ("单智能体完成", "接口契约已锁定", "改动文件互不重叠", "可独立验证"):
            self.assertIn(term, instructions)
        self.assertIn("一个完整需求优先一个 PR", read(".github/pull_request_template.md"))
        self.assertIn("不得代批或合并", workflow("agent-dispatch"))
        self.assertIn("在原 PR 修复，不另拆单、不代批、不合并", workflow("agent-fix"))
        guide = read("docs/ops/agent-workflow-runbook.md")
        for term in ("只建单不启动开发", "全流程委托至 develop", "不能审批自身", "发布到 main 后启用",
                     "新 SHA 拒绝旧批准", "回退 PR 恢复旧版工作流", "不得关闭分支保护", "#376"):
            self.assertIn(term, guide)

    def test_required_checks_and_full_regression(self):
        rules = json.loads(read(".github/rulesets/develop.json"))
        self.assertEqual(rules["enforcement"], "active")
        status, = (r["parameters"] for r in rules["rules"] if r["type"] == "required_status_checks")
        self.assertTrue(status["strict_required_status_checks_policy"])
        required = {check["context"] for check in status["required_status_checks"]}
        code = ast.parse(read("scripts/agent-workflow.py"))
        declared, = (ast.literal_eval(s.value) for s in code.body if isinstance(s, ast.Assign)
                     and isinstance(s.targets[0], ast.Name) and s.targets[0].id == "REQUIRED")
        ci = workflow("ci")
        names = re.search(r"check: \[([\w, ]+)\]", job(ci, "results"))[1].split(", ")
        self.assertEqual(set(names), {"go", "integration", "web", "db", "image", "iac"})
        self.assertEqual(required, set(names) | {"gitleaks", "risk-gate", "claude-review"})
        self.assertEqual(declared, required)
        self.assertIn("true/success|false/skipped) ;; *) exit 1", job(ci, "results"))
        self.assertIn("cancel-in-progress: true", ci)
        self.assertIn("hashFiles('Makefile', 'go.mod', 'go.sum', '.golangci.yml')", job(ci, "lint"))
        self.assertIn('if [ "$runs" -eq 0 ]', workflow("pr-sync"))
        self.assertIn("cron: '23 19 * * *'", workflow("ci-nightly"))
        self.assertIn('gh workflow run ci.yml -R "$REPO" --ref develop', workflow("ci-nightly"))

    def test_ci_measurement_boundaries(self):
        guide = read("docs/ops/agent-workflow-runbook.md")
        for run, wall, minutes in ((51810786461, 232, "8.90"), (51812271367, 184, "8.65")):
            self.assertRegex(guide, rf"/actions/runs/{run}\) 用时 {wall} 秒，累计 {re.escape(minutes)} (?:runner )?分钟")
        self.assertRegex(guide, r"51801915589.*TestSharePost_ConcurrentSameUser.*2 次分享，期望 1 次.*#284")
        self.assertIn("回放不计为实际节省", guide)
        # #384 验证段的摘要由来源采集核对。按相同口径复算两轮差值，不把自动验证截止时间当作可合并时间。
        before, after = (256, 1218, 222), (214, 1123, 94)  # 秒、百分之一 runner 分钟、lint 秒
        self.assertEqual([a - b for a, b in zip(before, after)], [42, 95, 128])
        self.assertEqual(after[0] - 180, 34)
        self.assertIn("人工等待及独立审查", guide)
        self.assertIn("各 job 执行秒数之和除以 60", guide)


class GoToolchain(unittest.TestCase):
    def test_build_and_net_versions(self):
        # 离线核对候选清单。远端镜像清单和 govulncheck 在本次依赖升级时另行核验。
        manifest = json.loads(subprocess.check_output(["go", "mod", "edit", "-json"]))
        version = manifest["Go"]
        self.assertRegex(version, r"^\d+\.\d+\.\d+$")
        self.assertGreaterEqual(tuple(map(int, version.split("."))), (1, 26, 12))
        builds = re.findall(r"(?m)^FROM --platform=\$BUILDPLATFORM golang:([\d.]+)@sha256:([0-9a-f]{64}) AS build$",
                            read("Dockerfile"))
        self.assertEqual(len(builds), 1)
        self.assertEqual(builds[0][0], version)
        if version == "1.26.12":
            self.assertEqual(builds[0][1], "32e4116251cf38ec753a68834050bf4c973d3fd6678ffc02a0d932d1bcd4b0f3")

        module = "golang.org/x/net"
        net, = (r["Version"] for r in manifest["Require"] if r["Path"] == module)
        self.assertFalse(any(r["Old"]["Path"] == module for r in manifest.get("Replace") or []))
        self.assertRegex(net, r"^v\d+\.\d+\.\d+$")
        self.assertGreaterEqual(tuple(map(int, net[1:].split("."))), (0, 64, 0))
        sums = read("go.sum").splitlines()
        for suffix in ("", "/go.mod"):
            self.assertTrue(any(line.startswith(f"{module} {net}{suffix} h1:") for line in sums))


class MarkdownModule(unittest.TestCase):
    def test_fixed_dependency(self):
        # 只读候选清单，不访问外部漏洞库。完整 govulncheck 在依赖升级时单独核对。
        module = "github.com/gomarkdown/markdown"
        manifest = json.loads(subprocess.check_output(["go", "mod", "edit", "-json"]))
        versions = [r["Version"] for r in manifest["Require"] if r["Path"] == module]
        self.assertEqual(len(versions), 1)
        self.assertFalse(any(r["Old"]["Path"] == module for r in manifest.get("Replace") or []))
        version = versions[0]
        self.assertRegex(version, r"^v\d+\.\d+\.\d+")
        if version.startswith("v0.0.0"):
            self.assertRegex(version, r"^v0\.0\.0-\d{14}-[a-f0-9]{12}$")
            _, stamp, revision = version.split("-")
            self.assertGreaterEqual(stamp, "20260724235538")
            if stamp == "20260724235538":
                self.assertEqual(revision, "61af6e1e6971")
        entries = {line.split()[1] for line in read("go.sum").splitlines()
                   if line.startswith(module + " ") and " h1:" in line}
        self.assertTrue({version, version + "/go.mod"} <= entries)


class ReplyDocs(unittest.TestCase):
    def test_tool_examples_and_permissions(self):
        design = read("docs/agent-reply-tools-design.md")
        examples = re.findall(r"(?m)^\| (\w+)\((\{.*?\})\) \| (\{.*\}) \|$", design)
        tools = {"site_search": "query", "get_post": "post_id", "web_search": "query"}
        self.assertCountEqual([name for name, _, _ in examples], tools.keys())
        for name, request, response in examples:
            self.assertEqual(list(json.loads(request)), [tools[name]])
            result = json.loads(response)
            self.assertEqual(result["status"], "ok")
            self.assertEqual(result["materials"][0]["number"], 1)
            self.assertNotIn("url", result["materials"][0])
        for term in ("全局机器人，公开圈发帖 @ 或超管手动", "本圈圈主手动 | 固定当前圈",
                     "公开圈评论 @、直接追问或命中回复规则的评论", "唯一响应者", "跨入口",
                     "权限查询失败 | 禁止 | 禁止 | 禁止", "自动发帖 | 不接入 | 不接入 | 不接入",
                     "发布前重查权限", "共用一次总截止时间", "禁止记录原始查询", "请求结束丢弃会话"):
            self.assertIn(term, design)

    def test_configuration_defaults(self):
        design = read("docs/agent-reply-tools-design.md")
        limits = {}
        for names, values in re.findall(r"(?m)^\| ([a-z_ /]+) \| ([\d /]+) \|", design):
            limits.update(zip(names.split(" / "), values.split(" / "), strict=True))
        self.assertEqual([limits[x] for x in ("max_calls", "max_web_calls", "max_results")], ["3", "1", "5"])
        self.assertEqual([limits[x] for x in ("web_daily_quota", "agent_web_daily_quota")], ["0", "0"])
        sections = {"reply_tools": dict(limits, enabled="false", web_enabled="false", allowed_tools="[]"),
                    "reply_search": dict(provider='"off"', perplexity_api_key='""', timeout_sec="4", country='""', languages="[]")}
        for section, expected in sections.items():
            go = read(f"pkg/conf/conf_aiagent_{section}.go")
            self.assertCountEqual(re.findall(r'mapstructure:"(\w+)"', go), expected)
            for setting in ("dev", "example"):
                cfg = read(f"configs/config.{setting}.yaml")
                block, = re.findall(rf"(?m)^  {section}:\n((?:    .*\n)+)", cfg)
                pairs = [line.split("#")[0].strip().split(": ", 1) for line in block.splitlines()]
                self.assertCountEqual([k for k, _ in pairs], expected)
                # 即使模板误填了密钥，错误中也只输出字段名。
                for key, value in pairs:
                    self.assertTrue(expected[key] == value, key)
        self.assertIn('json:"-" yaml:"perplexity_api_key"', read("pkg/conf/conf_aiagent_reply_search.go"))

    def test_admin_roundtrip(self):
        api = read("docs/api/agent-reply-tools.md")
        fenced = re.findall(r"\x60{3}json\n(.*?)\n\x60{3}", api, re.S)
        capabilities, create, update, circle, saved = map(json.loads, fenced)
        self.assertEqual(capabilities["data"]["tools"]["web_search"], "not_configured")
        self.assertEqual(create["auto_config"], saved["auto_config"])
        self.assertTrue(update["auto_config"]["reply_tools"]["web_search"])
        self.assertEqual(circle["auto_config"]["reply_tools"], {"get_post": True})
        self.assertFalse(saved["effective_reply_tools"]["site_search"])
        self.assertTrue(saved["auto_config"]["reply_tools"]["site_search"])
        for term in ("GET /agent/reply-tools", "GET /circle/agent/reply-tools", "返回 400", "整单 403",
                     "返回 404", "编辑保留原值", "按字段原子合并", "显式 false 保留",
                     "默认每天 3 次", "显式 0 不联网", "no_quota", "仅全局机器人可选", "禁止回传"):
            self.assertIn(term, api)
        self.assertIn("](agent-reply-tools.md)", read("docs/api/ai-agent-admin-api.md"))
        self.assertIn("](api/agent-reply-tools.md)", read("docs/circle-agent-manage-api.md"))

    def test_rollout_and_external_verification_boundary(self):
        design = read("docs/agent-reply-tools-design.md")
        for term in ("[get_post]", "开启站内搜索前先核对索引同步", "联网单独评审", "status=ok", "duration_ms",
                     "以访客身份打开站内来源", "按各自单价计费", "aiagent.reply_tools.enabled=false", "日账本不增长"):
            self.assertIn(term, design)
        guide = read("docs/agent-reply-web-search.md")
        for term in ("search_type=fast", "公开上下文改写", "站内后联网", "不占联网次数或日额度", "max_web_calls",
                     "未变更生产配置", "双日额度", "失败不退、不重试", "不要通过删除配置段回退",
                     "通过验证和审批前保持线上关闭", "新加坡非生产环境验证", "单次超时 4 秒", "P95 ≤ 2 秒",
                     "前五来源命中数 / 命中率", "实际费用与币种", "候选 SHA", "回复自然度", "端到端延迟"):
            self.assertIn(term, guide)
        self.assertIn("发版后由维护者实测复核", guide)
        self.assertIn("六项确定性检查仍阻断部署", guide)
        # 本地桩不能替代本版真实模型与搜索证据。每条样本必须明确记录状态。
        self.assertNotIn("| 未填 |", guide)
        rows = re.findall(r"(?m)^\| (.+?) \| [^|\n]+ \| (unverified|已实测[^|\n]+) \|$", guide)
        self.assertCountEqual([q for q, _ in rows], [
            "@miemie 总结最近的大新闻。", "Go 1.26 有什么新特性", "C++ 内存模型怎么理解", "如何防范密码泄露",
            "微信昨晚崩了吗", "如何关闭私信通知", "多少钱？", "再看看站里大家怎么说",
        ])
        for query, _ in rows:
            self.assertIn("| " + query + " |", design)


if __name__ == "__main__":
    unittest.main()
