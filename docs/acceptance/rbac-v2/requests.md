# 从浏览器请求查到审计事件

下表摘自主验 Chromium 的一次连续操作。[页面步骤](primary/base/rbac-chromium/browser-steps.ndjson)记录当时的操作者、目标和预期。点击 HTTP 状态查看网络记录，点击事件名核对同一请求在数据库中的审计结果。版本列只展示该次操作引起的变更。

| 场景 | 浏览器上下文 | HTTP | 审计事件 | 原因或结果 | 版本 |
| --- | --- | --- | --- | --- | --- |
| 甲管新建资料维护员 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L67) | [CreateRole](primary/base/rbac-chromium/audit.txt#L25) | 成功 | 0 → 1 |
| 配置角色操作 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L74) | [SetRolePermissions](primary/base/rbac-chromium/audit.txt#L27) | 成功 | 1 → 2 |
| 授权林读甲乙、改甲 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L94) | [CreateGrant](primary/base/rbac-chromium/audit.txt#L31) | 成功 | 0 → 1 |
| 林修改甲 | D2 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L108) | [UpdateUser](primary/base/rbac-chromium/audit.txt#L35) | 成功 | 2 → 3 |
| 林试改乙 | D2 | [404](primary/base/rbac-chromium/browser-chromium.ndjson#L113) | [UpdateUser](primary/base/rbac-chromium/audit.txt#L36) | TARGET_NOT_FOUND | — |
| 林查询不存在的用户 | D2 | [404](primary/base/rbac-chromium/browser-chromium.ndjson#L114) | [GetUser](primary/base/rbac-chromium/audit.txt#L37) | TARGET_NOT_FOUND | — |
| 对照不可见的丙 | D2 | [404](primary/base/rbac-chromium/browser-chromium.ndjson#L115) | [GetUser](primary/base/rbac-chromium/audit.txt#L38) | TARGET_NOT_FOUND | — |
| 再单独授予读取甲 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L141) | [CreateGrant](primary/base/rbac-chromium/audit.txt#L45) | 成功 | 0 → 1 |
| 模拟改甲，允许 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L153) | [InspectAccess](primary/base/rbac-chromium/audit.txt#L50) | 成功 | — |
| 模拟改乙，拒绝 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L154) | [InspectAccess](primary/base/rbac-chromium/audit.txt#L51) | 成功 | — |
| 模拟读甲，命中两个来源 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L155) | [InspectAccess](primary/base/rbac-chromium/audit.txt#L52) | 成功 | — |
| 撤销维护授权 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L165) | [RevokeGrant](primary/base/rbac-chromium/audit.txt#L55) | 成功 | 1 → 2 |
| 林在另一个原会话尝试编辑 | D3 | [403](primary/base/rbac-chromium/browser-chromium.ndjson#L183) | [UpdateUser](primary/base/rbac-chromium/audit.txt#L62) | FORBIDDEN | — |
| 原会话再读乙 | D3 | [404](primary/base/rbac-chromium/browser-chromium.ndjson#L184) | [GetUser](primary/base/rbac-chromium/audit.txt#L63) | TARGET_NOT_FOUND | — |
| 暂停剩余只读授权 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L193) | [SuspendGrant](primary/base/rbac-chromium/audit.txt#L66) | 成功 | 1 → 2 |
| 恢复只读授权 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L210) | [ResumeGrant](primary/base/rbac-chromium/audit.txt#L74) | 成功 | 2 → 3 |
| 调整授权截止时间 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L229) | [ReplaceGrant](primary/base/rbac-chromium/audit.txt#L81) | 成功 | 3 → 4 |
| 到期后另建有效授权 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L251) | [CreateGrant](primary/base/rbac-chromium/audit.txt#L89) | 成功 | 0 → 1 |
| 停用角色 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L261) | [DisableRole](primary/base/rbac-chromium/audit.txt#L94) | 成功 | 2 → 3 |
| 恢复角色 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L273) | [EnableRole](primary/base/rbac-chromium/audit.txt#L99) | 成功 | 3 → 4 |
| 移除角色操作 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L288) | [SetRolePermissions](primary/base/rbac-chromium/audit.txt#L103) | 成功 | 4 → 5 |
| 重新加入操作 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L300) | [SetRolePermissions](primary/base/rbac-chromium/audit.txt#L108) | 成功 | 5 → 6 |
| 为新增操作补配范围 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L318) | [ReplaceGrant](primary/base/rbac-chromium/audit.txt#L116) | 成功 | 1 → 2 |
| 提升为管理员 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L334) | [SetPlatformAdmin](primary/base/rbac-chromium/audit.txt#L121) | 成功 | 2 → 3 |
| 降回普通用户 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L346) | [SetPlatformAdmin](primary/base/rbac-chromium/audit.txt#L128) | 成功 | 3 → 4 |
| 禁用用户 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L360) | [DisableUser](primary/base/rbac-chromium/audit.txt#L137) | 成功 | 4 → 5 |
| 恢复用户 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L369) | [EnableUser](primary/base/rbac-chromium/audit.txt#L142) | 成功 | 5 → 6 |
| 强制退出 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L378) | [RevokeUserSessions](primary/base/rbac-chromium/audit.txt#L147) | 成功 | 6 → 7 |
| 重置密码 | D0 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L387) | [ResetPassword](primary/base/rbac-chromium/audit.txt#L154) | 成功 | 7 → 8 |
| 重新设密 | D2 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L396) | [SetPassword](primary/base/rbac-chromium/audit.txt#L160) | 成功 | 8 → 9 |
| 本人修改密码 | D2 | [200](primary/base/rbac-chromium/browser-chromium.ndjson#L399) | [ChangePassword](primary/base/rbac-chromium/audit.txt#L162) | 成功 | 9 → 10 |

D0、D2、D3 是浏览器上下文的记录标签。乙在允许读取但不允许编辑的范围内，写入查询找不到匹配目标，返回 404。撤销维护授权后，林仍有对甲的独立只读来源，已无编辑操作，直接编辑返回 403。访问检查接口的 200 表示模拟过程完成，判定依据见[页面断言](../../../web/tests/e2e/rbac.spec.ts#L218)和[允许与拒绝对照](primary/base/rbac/scenarios.ndjson)。

[独立授权来源截图](primary/base/rbac-chromium/chromium-other-sources.png) · [撤销预览截图](primary/base/rbac-webkit/webkit-revoke-impact.png) · [授权及审计截图](primary/base/rbac-chromium/chromium-audit.png)

## 四组请求和审计对照

仅列出浏览器网络摘要和审计表中均有同一请求编号的事件。CLI 初始化、后端探针以及无需单独记审计的请求均保留在各自原始记录中。另按浏览器测试输出逐条核对带操作编号的 52 项检查，四组中的事件数均与原始断言一致。批量授权按同一操作编号列出多条事件，因此统计以事件为单位。

| 验证 | 浏览器 | 关联到浏览器的审计事件数 | 来源 |
| --- | --- | ---: | --- |
| 主验 | chromium | 211 | [网络](primary/base/rbac-chromium/browser-chromium.ndjson) · [审计](primary/base/rbac-chromium/audit.txt) · [操作编号](primary/base/rbac-chromium/rbac-audit.ndjson) |
| 主验 | webkit | 216 | [网络](primary/base/rbac-webkit/browser-webkit.ndjson) · [审计](primary/base/rbac-webkit/audit.txt) · [操作编号](primary/base/rbac-webkit/rbac-audit.ndjson) |
| 独立复验 | chromium | 215 | [网络](independent/base/rbac-chromium/browser-chromium.ndjson) · [审计](independent/base/rbac-chromium/audit.txt) · [操作编号](independent/base/rbac-chromium/rbac-audit.ndjson) |
| 独立复验 | webkit | 215 | [网络](independent/base/rbac-webkit/browser-webkit.ndjson) · [审计](independent/base/rbac-webkit/audit.txt) · [操作编号](independent/base/rbac-webkit/rbac-audit.ndjson) |

[下载请求与事件索引](baseline/browser-audit.tsv)，共 857 条。浏览器和审计两列均按本目录相对路径及原始行号定位。数据库时间为 UTC，主记录采用上海时间。
