# S-2026-312 · 帖子计数迁移

```json
{
  "id": "S-2026-312",
  "goal": "将展示计数迁出帖子主表",
  "owner": "项目维护者",
  "start": "2026-11-28",
  "end": "2026-11-29",
  "status": "已归档",
  "deliveries": [
    {"issue":313,"prs":[317,322],"versions":[],"standalone":"v0.9.2","run":46148530550},
    {"issue":314,"prs":[318,323],"versions":["v0.10.0"],"run":46159813230},
    {"issue":315,"prs":[319,325],"versions":["v0.10.1"],"run":46162091732},
    {"issue":316,"prs":[321,326],"versions":[],"standalone":"v0.10.1","run":46214715808}
  ]
}
```

## 目标与范围

降低浏览、评论、点赞、收藏计数引发的主表写入和 CDC 负载。保留热度、分享与旧客户端语义。见 [#312](https://github.com/l0sgAi/qubar/issues/312)。

## 关键决策与依据

2026-11-28 先建不进 CDC 的窄表，双写、校准后才切换读写，给旧版本留出兼容窗口。11 月 29 日单独收窄 sink 白名单，避免把下发配置计为新产品版。

## 交付清单

| 需求 | 实现与发布 PR | 实际交付 |
|---|---|---|
| [M1 #313](https://github.com/l0sgAi/qubar/issues/313) | [317](https://github.com/l0sgAi/qubar/pull/317) / [322](https://github.com/l0sgAi/qubar/pull/322) | [迁移运行](https://github.com/l0sgAi/qubar/actions/runs/46148530550) |
| [R1 #314](https://github.com/l0sgAi/qubar/issues/314) | [318](https://github.com/l0sgAi/qubar/pull/318) / [323](https://github.com/l0sgAi/qubar/pull/323) | [v0.10.0](https://github.com/l0sgAi/qubar/releases/tag/v0.10.0) |
| [R2 #315](https://github.com/l0sgAi/qubar/issues/315) | [319](https://github.com/l0sgAi/qubar/pull/319) / [325](https://github.com/l0sgAi/qubar/pull/325) | [v0.10.1](https://github.com/l0sgAi/qubar/releases/tag/v0.10.1) |
| [D1 #316](https://github.com/l0sgAi/qubar/issues/316) | [321](https://github.com/l0sgAi/qubar/pull/321) / [326](https://github.com/l0sgAi/qubar/pull/326) | [单独下发](https://github.com/l0sgAi/qubar/actions/runs/46214715808)，沿用 v0.10.1 |

## 验收证据

[源站复测及采样条件](../../../loadtest-report-20261129.md)记录主表更新量变化。历史版本没有 v3 逐条报告，报告中的 v0.10.2 是当时的部署候选。

## 遗留风险与阻塞

回退旧读源前需核实校准和双写状态。当前部署与启用事实须实时核对。

## 下一步

负责人在下一次计数策略变更时复测同负载并复核 CDC 字段。

## 归档与勘误

2026-12-28 依据上述历史记录补档。后续按日期追加事实与证据，保留原结论。
