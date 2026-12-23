# 缺陷、退回与复验

## 首次冻结后退回

第一次冻结摘要为 `ec916c25fb500880f44709834aa855312261207bd1ff80e1f2ce73f778c7a1b0`。完整流水线通过，独立核验业务差异时仍发现以下问题。该版本未签收。[首轮独立记录](review1/rejection.md)及[同输入实测](review1/extra-results/reviewer.ndjson)保留原始结论。

| 问题 | 复现及风险 | 修复和独立复验 |
| --- | --- | --- |
| R39、R34 与 AX07 的操作差集错误 | 对使用 G2 读取 U11 至 U30 的主体仅改截止时间，首轮请求 fb1d89eb-d782-4134-a3ed-26b154c6a882 同时报新增和移除读取。审计会让核对者误认发生改权。 | 按每条记录的有效操作代次计算前后集合，另列有效期、条件计数和范围变化。独立复测两个差集均为空，成功审计与预览同义。 |
| 授权详情与撤销预览遗漏其他有效来源 | G1 可读写 U01 至 U10，G3 单独读取 U05。预览撤销任一授权，只给出通用提示，无法判断实际保留多少目标。 | 后端按主体、操作列出本次移除之外的有效来源。前端详情显示来源 ID 及条件。撤 G1 后保留 U05 的读权，编辑无其他来源。撤 G3 时 G1 完全覆盖，G2 不覆盖。整批撤销排除同批全部授权。动态条件仍要求检查具体目标。 |

本次修复保留原有契约。第二次冻结的 [10 个变动文件](baseline/retest.json) 包括修复、授权页面和补充回归。复验使用 [相同输入](independent/extra-results/reviewer.ndjson)、[事务与审计回归](primary/base/integration/go.txt)、[授权详情](primary/base/rbac-chromium/chromium-other-sources.png) 及 [撤销预览](primary/base/rbac-webkit/webkit-revoke-impact.png)。两次完整结果分别见 [主验](primary/verify.txt) 和 [独立复验](independent/verify.txt)。

## 开发联调及验收脚本修正

| 范围 | 现象和处理 | 最终核对 |
| --- | --- | --- |
| 委派启用账号 | 已禁用的目标在 R10 确认阶段被当作不可读取，导致 503。修复目标身份投影，继续按写入权限、状态与版本校验。 | [R10 回归](primary/base/integration/go.txt) 的 TestUS07R10ProjectedIdentity 和 [真实请求](primary/base/rbac/http.ndjson)。 |
| 应用主体隔离 | 初版同 ID 对照没有真正使用用户局部 ID。单独签发测试提供方的同号样本，再按三元组核对结果。 | [F3 请求与来源](primary/extensions/F3/probes.json) 和 [独验 F3](independent/extensions/F3/probes.json)。 |
| 存储确认中断 | 事务已提交而回执丢失可能被当成普通失败。通过故障注入核对已提交状态和事件，界面不自动重发。 | [实库故障测试](primary/base/integration/go.txt) 及 [浏览器断流](primary/base/chromium/browser-stream.ndjson)。 |
| 补测输入 | R34 首次未带原生效时刻，服务端按约定拒绝。连续建立大量登录还触发来源限流。补传原开始时间，按真实时间窗错开补测，未调整服务配置。 | [13 个操作事由边界](supplement/access/result.ndjson) 和 [重跑记录](supplement/access/run.txt)。 |
| 旧版切换脚本 | 探针在恢复后误沿用了子调用的数据库变量。用子进程隔离恢复并从原始 V1 再执行登录、恢复、上线和重放。 | [初次日志](independent/legacy.txt)、[重跑日志](independent/mg04.txt) 与 [切换证据](independent/mg04-results/transition.ndjson)。 |
| 浏览器缺失编辑器 | 模拟响应的默认 JSON 媒体类型触发严格客户端保护，导致等待选项超时。将相同内容分别用正确和错误的类型再测。 | [首次超时](independent/extra-results/edge.ndjson)、[正确媒体类型](independent/extra-results/editor-typed.ndjson) 与 [错误媒体类型](independent/extra-results/editor-mime.ndjson)。两浏览器都没有错误提交。 |

首轮故障和补测脚本失败记录仅用于追溯。每次业务版本变更重新冻结并重跑主流程、权限矩阵、生产检查及故障对照。确认范围为本机验收输入。
