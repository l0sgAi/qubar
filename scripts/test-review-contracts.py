"""复核 #423、#424 的候选契约和 #426 演练记录。真实模型及事件留给默认分支验收。"""
import hashlib
import json
from pathlib import Path
import re
import shlex
import sys
import unittest


ROOT = Path(__file__).resolve().parents[1]


def read(path):
    return (ROOT / path).read_text(encoding="utf-8")


# 离线使用已有 wheel 的纯 Python 模块，不加载平台相关的二进制扩展。
wheel, = (ROOT / "deploy/iac/offline").glob("pyyaml-*.whl")
digest, = (line.split()[0] for line in read("deploy/iac/wheels.sha256").splitlines()
           if line.endswith("/" + wheel.name))
if wheel.is_symlink() or hashlib.sha256(wheel.read_bytes()).hexdigest() != digest:
    raise ValueError("离线 YAML 解析器与清单不符")
sys.path.insert(0, str(wheel))
from yaml import safe_load


def action(name):
    """只检查实际传给 Claude 的参数，注释、示例和其他步骤不能替代。"""
    workflow = safe_load(read(f".github/workflows/{name}.yml"))
    (job, inputs), = ((job, step["with"]) for job in workflow["jobs"].values() for step in job.get("steps", [])
                      if step.get("uses", "").startswith("anthropics/claude-code-action@"))
    args = re.sub(r"\$\{\{\s*([\w.]+)\s*\}\}", r"${{\1}}", inputs["claude_args"])
    tokens = shlex.split(args)
    flags = dict(zip(tokens[::2], tokens[1::2]))
    if len(flags) * 2 != len(tokens):
        raise ValueError(f"{name} 缺失参数或重复指定选项")
    if "--json-schema" in flags:
        flags["--json-schema"] = json.loads(flags["--json-schema"])
    return inputs["prompt"], flags, job.get("permissions", workflow["permissions"])


def section(text, title):
    header = re.search(rf"(?m)^(#+) [^\n]*{re.escape(title)}[^\n]*$", text)
    if not header:
        raise ValueError(f"缺失章节 {title}")
    return re.split(rf"(?m)^#{{1,{len(header[1])}}} ", text[header.end():], maxsplit=1)[0]


class Contracts(unittest.TestCase):
    guide = read("docs/ops/agent-workflow-runbook.md")
    instructions = read("CLAUDE.md")
    skill = read(".agents/skills/qubar-skill/SKILL.md")

    def require(self, text, *terms):
        self.assertEqual([term for term in terms if term not in text], [], "缺失契约")


class Harness(Contracts):
    def test_hard_limits_and_recovery(self):
        rules = section(self.skill, "产品可用性与防过度防御")
        self.require(rules, "fail-closed", "鉴权", "私密圈/私信", "配额", "SSRF", "密钥",
                     "查询改写", "追问指代", "工具调用", "结构化", "清洗", "@mention", "Markdown",
                     "不得消耗配额", "重试", "系统故障", "越权请求", "可执行指引")
        self.assertRegex(rules, "自愈.*降级.*澄清.*拒绝")

    def test_design_walkthrough(self):
        design = section(self.skill, "设计文档范式")
        self.require(design, "真实用户旅程走查表", "模糊", "符号", "数字", "无害", "多轮追问", "@mention")
        self.assertRegex(design, r"至少\s*[5五]\s*条.*输入.*处理链路.*用户可见")

    def test_shared_instructions(self):
        self.assertTrue((ROOT / "AGENTS.md").samefile(ROOT / "CLAUDE.md"))
        rules = section(self.instructions, "产品可用性与测试质量")
        self.require(rules, "低误杀", "不越权", "同等", "fail-closed", "结构化", "自愈", "配额", "重试")

    def test_positive_cases_and_external_evidence(self):
        tests = section(self.skill, "测试质量与反 Mock")
        for text in (tests, section(self.instructions, "产品可用性与测试质量")):
            self.require(text, "成对", "真实", "前端", "LLM", "契约", "空白实测表", "unverified", "人工")
        self.require(tests, "必放行", "Markdown", "用户可感知", "权限", "计费", "未覆盖", "端到端")

    def test_blocking_review_dimensions(self):
        prompt, flags, permissions = action("claude-review")
        self.assertEqual(permissions["contents"], "read")
        self.assertEqual(permissions["statuses"], "write")
        self.assertRegex(prompt, r"\$\{\{\s*steps\.policy\.outputs\.prompt\s*\}\}")
        self.assertCountEqual(flags["--allowedTools"].split(","), [
            "Read", "Glob", "Grep", "mcp__github_inline_comment__create_inline_comment",
            "Bash(gh pr diff:*)", "Bash(gh pr view:*)", "Bash(gh issue view:*)", "Bash(git log:*)",
            "Bash(git diff:*)", "Bash(git show:*)", "Bash(go test:*)"])
        schema = flags["--json-schema"]
        dimensions = schema["properties"]["dimensions"]
        self.assertIn("dimensions", schema["required"])
        self.assertCountEqual(dimensions["required"], ["requirement", "implementation", "system"])
        for key in dimensions["required"]:
            field = dimensions["properties"][key]
            self.assertIn("status", field["required"])
            self.assertCountEqual(field["properties"]["status"]["enum"], ["pass", "fail", "unverified"])
        rules = read(".github/claude-review/rules.md")
        self.require(section(rules, "需求正确性"), "验收标准")
        implementation = section(rules, "实现一致性")
        self.require(implementation, "Mock", "成对", "用户契约", "unverified")
        system = section(rules, "系统层面正确性")
        self.require(system, "误杀", "推演", "重试", "配额")
        for dimension in (implementation, system):
            self.assertRegex(dimension, r"(?s)blocking.*`fail`")
        self.assertRegex(system, r"3\s*[~～至–-]\s*5\s*条.*真实")

    def test_explicit_models_and_review_policy(self):
        # #435 允许受审策略更新，固定的是配置来源，不把 #426 当年的模型锁到后续版本。
        _, flags, _ = action("claude-review")
        self.assertEqual(flags["--model"], "${{steps.policy.outputs.model}}")
        self.assertEqual(flags["--max-turns"], "${{steps.policy.outputs.turns}}")
        config = json.loads(read(".github/claude-review/config.json"))
        self.assertRegex(config["model"], r"^claude-[a-z]+(?:-\d+)+$")
        self.assertTrue(1 <= config["max_turns"] <= 100)
        for name in ("agent-dispatch", "agent-fix", "agent-patrol", "issue-review"):
            with self.subTest(workflow=name):
                _, flags, _ = action(name)
                self.assertRegex(flags["--model"], r"^claude-[a-z]+(?:-\d+)+$")
                manual = section(self.guide, "需求开工前审查" if name == "issue-review" else "怎么审")
                self.require(manual, name, "--model " + flags["--model"])
        self.assertCountEqual(action("agent-patrol")[1]["--allowedTools"].split(","), ["Read", "Glob", "Grep"])

    def test_review_guide_and_diagnostics(self):
        self.require(section(self.guide, "怎么审"), "req", "impl", "sys", "误杀", "Mock", "blocking", "fail")
        self.require(section(self.guide, "是红的"), "differs from main", "invalid develop review policy", "blocking")

    def test_templates_and_agent_instructions(self):
        task = safe_load(read(".github/ISSUE_TEMPLATE/task.yml"))
        fields = {item["id"]: item for item in task["body"] if "id" in item}
        self.assertIs(fields["acceptance"]["validations"]["required"], True)
        self.require(fields["acceptance"]["attributes"]["description"], "真实口语", "反误杀", "必放行", "真实输入")
        checks = re.findall(r"(?m)^- \[ \] (.+)$", read(".github/pull_request_template.md"))
        self.assertTrue(any(all(t in c for t in ("成对", "必放行", "反误杀", "真实输入")) for c in checks))
        self.assertTrue(any("抽检" in c and "unverified" in c for c in checks))
        for name in ("agent-dispatch", "agent-fix"):
            prompt, _, _ = action(name)
            self.require(prompt, "反误杀", "成对", "真实输入", "make verify")
            for text in (fields["notes"]["attributes"]["description"], prompt):
                self.require(text, "意图正则", "为何不能", "架构隔离", "结构化协议")

    def test_cutover_after_main_sync(self):
        self.require(section(self.guide, "策略更新与重审"), "受保护", "develop", "main", "claude-review.yml",
                     "模型调用", "重审", "必需状态", "回退")


class IssueReview(Contracts):
    def test_shared_read_only_checklist(self):
        path = ".agents/skills/issue-review/SKILL.md"
        skill = read(path)
        self.require(skill, "只读", "绝不修改", "绝不触发开发", "维护者")
        self.require(section(skill, "`ux`"), "正则", "摩擦", "自愈")
        self.require(section(skill, "`codebase`"), "file:line", "路由", "白名单", "隐藏约束")
        self.require(section(skill, "`scope`"), "拆单", "高风险", "过度工程")
        self.require(section(skill, "`testability`"), "反误杀", "真实口语", "真实样本", "唯一答案")
        prompt, _, permissions = action("issue-review")
        self.require(prompt, path, "file:line", "绝不改标签")
        self.assertEqual(permissions, {"contents": "read", "issues": "write", "actions": "read", "id-token": "write"})

    def test_issue_review_handoff(self):
        self.require(self.instructions, "issue-review", ".agents/skills/issue-review/SKILL.md")
        self.require(section(self.guide, "需求开工前审查"), "agent:triage", "agent:ready", "agent:local",
                     "/review-issue", "写权限", "ISSUE_REVIEW_DAILY_LIMIT", "去重", "手动派发", "排障", "main")

    def test_recorded_rehearsal(self):
        record = section(self.guide, "#426 验收与发布后复核")
        self.require(record, "/pull/426", "954ceab", "#420", "revise", "claude-opus-5-6", "claude-sonnet-5-6",
                     "request.js", "guest-access.js", "auth.go", "Success.vue", "unverified", "main", "/review-issue")


if __name__ == "__main__":
    unittest.main()
