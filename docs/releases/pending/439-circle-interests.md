# 公开圈创建时的兴趣分类

```json
{
  "schema": 1,
  "id": "439-circle-interests",
  "issues": [439],
  "sprints": [],
  "type": "新增",
  "components": ["api", "web", "db", "docs"],
  "contracts": ["docs/api/circle-classification.md", "docs/design/circle-interests.md", "docs/pgsql-ddl/circle.md", "docs/pgsql-ddl/smart-search.md", "docs/design/evidence/439/README.md"],
  "impact": "创建向导取消分类必选。新公开圈可异步识别多分类和语义标签。管理员可独立配置与测试分类和搜索。",
  "config": "站点管理员分别保存两项配置，密钥沿用平台加密保护，分类额度独立。",
  "defaults": "分类未配置时关闭。仅创建时尝试一次，全站每日三千次，每人三十次，含测试。",
  "migrations": "新增主分类来源、资料版本、辅助分类及标签列，仅全空目录初始化内置分类。",
  "compatibility": "旧应用可继续读写，旧客户端有效主分类保留。仅圈主可改或清除，详情和审核仍只使用主分类。",
  "manual_steps": "启用前核对目录、供应商数据处理及费用，在获准环境抽检真实效果与私密隔离。",
  "risks": "启用会外发新公开圈资料与启用目录，模型可能误分类，进程退出或过载可丢弃任务。",
  "rollback": "关闭分类并回退应用与前端，保留兼容列与配置。已生成的主分类仍可人工编辑。",
  "verification": "覆盖真实数据库、缓存、登录角色、并发条件写、协议与双语界面。已用本地模型抽检，外部供应商和人工质量结论待验。",
  "activation": "默认关闭，目标环境实际启用状态待维护者确认。"
}
```
