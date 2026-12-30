# 全站默认综合搜索并统一登录引导

```json
{
  "schema": 1,
  "id": "420-unified-search",
  "issues": [420],
  "sprints": [],
  "type": "新增",
  "components": ["api", "web", "docs"],
  "contracts": ["docs/unified-search-design.md", "docs/api/guest-access-api.md", "docs/mention-frontend-api.md"],
  "impact": "全站普通检索默认综合展示帖子、圈子和公开用户资料。主动检索含主页关键词筛选要求登录，访客仍可浏览公开内容。",
  "config": "无新增配置或第三方服务。使用现有检索、数据库和缓存。",
  "defaults": "综合召回每类最多一百项，排序窗口十分钟，重新取数校验当前权限。普通搜索无需模型。",
  "migrations": "无。",
  "compatibility": "登录后的分类接口与旧分类链接保持原契约，访客和失效会话主动检索改为返回未授权。旧客户端需升级登录引导。",
  "manual_steps": "联调登录回跳、桌面移动键盘操作、索引同步、跨账号和退圈撤权。",
  "risks": "同时查询三类索引会增加首屏负载。授权复核依赖数据库，窗口过期或换账号需重搜。",
  "rollback": "前后端同步回退，隔离旧客户端的匿名检索入口，临时窗口自然过期。",
  "verification": "覆盖访客浏览与拦截、十九项跨类型翻页、游标错用、撤权、部分失败，并在独立索引对照单类和综合首屏及续页。",
  "activation": "部署新版前后端后生效，无独立开关。"
}
```
