<!-- 一个完整需求优先一个 PR，允许多个 commit；目标分支 develop。规则见 CLAUDE.md -->

Closes #

## 改动

-

## 发布范围与验收

- Sprint / 变更片段 / 设计与契约链接（如不涉及说明原因）
- 需求条款、用例 ID、预期和实测证据
- 配置、默认开关、人工启用条件、兼容性与回退

## 验证

- [ ] `make verify` 通过
- [ ] 手动验证（`make dev-up && make dev-run` 后调用的接口 / 观察到的结果）：

## 未验证 / 已知限制

<!-- 例如：开发栈无 CDC，ES 同步未验证；依赖 S3 / OAuth / 邮件的路径未验证 -->

## 风险

- [ ] 触及高风险路径（迁移、部署、CI、鉴权 / 加密 / SSRF、配置、agent 规则）：已说明影响，保留 `risk:high`，须真人或经全流程授权的 Agent 审批，不开 auto-merge
- [ ] 包含迁移：兼容正在运行的旧版本应用（expand / contract，见 migrations/README.md）
