# 升级 API 构建工具链至 Go 1.26.12

```json
{
  "schema": 1,
  "id": "344-go-toolchain",
  "issues": [
    344
  ],
  "sprints": [],
  "type": "修复",
  "components": [
    "api",
    "infra",
    "workflow"
  ],
  "contracts": [],
  "impact": "API 使用 Go 1.26.12 构建，包含 HTTP 和多段表单处理的安全修复。保留已满足修复要求的 golang.org/x/net v0.65.0。",
  "config": "无新增配置或密钥。",
  "defaults": "持续集成从模块清单读取 Go 版本，构建镜像固定到同一补丁版本和多架构索引摘要。",
  "migrations": "无数据库迁移。",
  "compatibility": "业务接口和数据格式不变。本地构建最低需要 Go 1.26.12。",
  "manual_steps": "禁用自动获取工具链的构建环境需预装兼容版本。",
  "risks": "标准库升级可能影响 HTTP 请求和多段表单的边界处理。",
  "rollback": "回退到旧版 API 镜像可能重新引入安全风险，优先使用已包含修复的可用版本。",
  "verification": "核对 Go 版本、构建镜像多架构索引和依赖校验和，构建 Linux 镜像，复查 GO-2026-7037、GO-2026-7039、GO-2026-7049、GO-2026-7051 和 GO-2026-7052。",
  "activation": "随重新构建的 API 镜像部署生效，无独立开关。"
}
```
