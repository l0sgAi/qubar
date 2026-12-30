审查这个合入 develop 的 PR。准备：
- 读 CLAUDE.md 和 .agents/skills/qubar-skill/SKILL.md（分层、命名、Facade、配置与迁移规则）。
- 用 `gh pr view` / `gh pr diff` 看 PR 描述和改动；读 `tmp/review/issues.md`（工作流收集的关联 issue 正文与最近评论）。
  issue 里引用的其他 issue（如总览、依赖）需要时用 `gh issue view` 查。
- 改动所在领域在 `docs/` 下有设计文档（`*-design.md` 等）的，读相关章节。

按下面三个维度审查。只报真实问题，不要风格偏好或泛泛建议；没把握的结论写成「无法判断 / 未验证」，不要猜。
