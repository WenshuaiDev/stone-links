# 浏览器证据导航

每个引擎单独从测试空库开始。主验与独立复验使用不同项目和会话。浏览器流程中账号与密码通过真实页面创建和设置，边界测试另设独立样本。请求记录保留端点、状态与编号，不含完整请求体或认证值。

<a id="rbac"></a>
## 主验收 · 角色与授权

### Chromium 141.0.7390.37

[运行结果](primary/base/rbac-chromium/browser-results.ndjson) · [步骤](primary/base/rbac-chromium/browser-steps.ndjson) · [网络请求](primary/base/rbac-chromium/browser-chromium.ndjson) · [编号核对](primary/base/rbac-chromium/rbac-audit.ndjson) · [实际审计](primary/base/rbac-chromium/audit.txt)

- RBAC 11.1 · 双会话、独立来源、撤权、到期、身份失效与审计 · 34.60 秒
- RBAC UI02–06 UI11 UI12 · 独立边界样本、并发版本、键盘和 50 人批次 · 4.17 秒

[audit](primary/base/rbac-chromium/chromium-audit.png) · [diff-1280](primary/base/rbac-chromium/chromium-diff-1280.png) · [diff-1440](primary/base/rbac-chromium/chromium-diff-1440.png) · [diff-390](primary/base/rbac-chromium/chromium-diff-390.png) · [events-1280](primary/base/rbac-chromium/chromium-events-1280.png) · [events-1440](primary/base/rbac-chromium/chromium-events-1440.png) · [events-390](primary/base/rbac-chromium/chromium-events-390.png) · [other-sources](primary/base/rbac-chromium/chromium-other-sources.png) · [review-1280](primary/base/rbac-chromium/chromium-review-1280.png) · [review-1440](primary/base/rbac-chromium/chromium-review-1440.png) · [review-390](primary/base/rbac-chromium/chromium-review-390.png) · [revoke-impact](primary/base/rbac-chromium/chromium-revoke-impact.png) · [scopes](primary/base/rbac-chromium/chromium-scopes.png) · [subjects-1280](primary/base/rbac-chromium/chromium-subjects-1280.png) · [subjects-1440](primary/base/rbac-chromium/chromium-subjects-1440.png) · [subjects-390](primary/base/rbac-chromium/chromium-subjects-390.png)

| 顺序 | 完成的关键动作 |
| ---: | --- |
| 1 | 01 · S0 单一管理员，乙管和四名普通账号完成设密，无授权的林只看本人 |
| 2 | 02 · 依赖联动、按操作绑定范围，原会话读甲乙且仅能编辑甲 |
| 3 | 03 · 双读取来源去重、模拟与实际一致、取消撤销零写入、撤销只影响一条 |
| 4 | 04 · 暂停恢复、真实截止、停启角色、移除和重新加入不复权 |
| 5 | 05 · 升降、禁用、恢复、强退、重置和改密，始终保留可用管理员 |
| 6 | 06 · 按接收方、批次、时间、请求及操作编号定位变更和拒绝 |
| 7 | UI12 · 键盘新建、关联、预览和取消恢复焦点 |
| 8 | UI02 UI06 · 跨会话冲突保留草稿，重读后显式提交，复制不带成员，取消删除 |
| 9 | UI04 UI11 · 跨页勾选、清空、50 人上限和三个视口 |
| 10 | UI05 UI12 · 仅用键盘搜索候选、移除条件，返回草稿、预览、取消和确认 |

### Webkit 26.0

[运行结果](primary/base/rbac-webkit/browser-results.ndjson) · [步骤](primary/base/rbac-webkit/browser-steps.ndjson) · [网络请求](primary/base/rbac-webkit/browser-webkit.ndjson) · [编号核对](primary/base/rbac-webkit/rbac-audit.ndjson) · [实际审计](primary/base/rbac-webkit/audit.txt)

- RBAC 11.1 · 双会话、独立来源、撤权、到期、身份失效与审计 · 45.88 秒
- RBAC UI02–06 UI11 UI12 · 独立边界样本、并发版本、键盘和 50 人批次 · 12.01 秒

[audit](primary/base/rbac-webkit/webkit-audit.png) · [diff-1280](primary/base/rbac-webkit/webkit-diff-1280.png) · [diff-1440](primary/base/rbac-webkit/webkit-diff-1440.png) · [diff-390](primary/base/rbac-webkit/webkit-diff-390.png) · [events-1280](primary/base/rbac-webkit/webkit-events-1280.png) · [events-1440](primary/base/rbac-webkit/webkit-events-1440.png) · [events-390](primary/base/rbac-webkit/webkit-events-390.png) · [other-sources](primary/base/rbac-webkit/webkit-other-sources.png) · [review-1280](primary/base/rbac-webkit/webkit-review-1280.png) · [review-1440](primary/base/rbac-webkit/webkit-review-1440.png) · [review-390](primary/base/rbac-webkit/webkit-review-390.png) · [revoke-impact](primary/base/rbac-webkit/webkit-revoke-impact.png) · [scopes](primary/base/rbac-webkit/webkit-scopes.png) · [subjects-1280](primary/base/rbac-webkit/webkit-subjects-1280.png) · [subjects-1440](primary/base/rbac-webkit/webkit-subjects-1440.png) · [subjects-390](primary/base/rbac-webkit/webkit-subjects-390.png)

| 顺序 | 完成的关键动作 |
| ---: | --- |
| 1 | 01 · S0 单一管理员，乙管和四名普通账号完成设密，无授权的林只看本人 |
| 2 | 02 · 依赖联动、按操作绑定范围，原会话读甲乙且仅能编辑甲 |
| 3 | 03 · 双读取来源去重、模拟与实际一致、取消撤销零写入、撤销只影响一条 |
| 4 | 04 · 暂停恢复、真实截止、停启角色、移除和重新加入不复权 |
| 5 | 05 · 升降、禁用、恢复、强退、重置和改密，始终保留可用管理员 |
| 6 | 06 · 按接收方、批次、时间、请求及操作编号定位变更和拒绝 |
| 7 | UI12 · 键盘新建、关联、预览和取消恢复焦点 |
| 8 | UI02 UI06 · 跨会话冲突保留草稿，重读后显式提交，复制不带成员，取消删除 |
| 9 | UI04 UI11 · 跨页勾选、清空、50 人上限和三个视口 |
| 10 | UI05 UI12 · 仅用键盘搜索候选、移除条件，返回草稿、预览、取消和确认 |

<a id="user"></a>
## 主验收 · 用户与登录

### Chromium 141.0.7390.37

[运行结果](primary/base/chromium/browser-results.ndjson) · [步骤](primary/base/chromium/browser-steps.ndjson) · [网络请求](primary/base/chromium/browser-chromium.ndjson) · [编号核对](primary/base/chromium/browser-audit.ndjson) · [实际审计](primary/base/chromium/audit.txt) · [故障注入](primary/base/chromium/browser-errors.ndjson) · [断连](primary/base/chromium/browser-stream.ndjson)

- F03 · 从唯一管理员到普通用户全生命周期 · 5.58 秒
- W01 · 外站、协议相对和多重编码返回地址 · 0.82 秒
- W09 · 登录和已认证页面的协议错误、超时、离线、网关及恢复 · 25.31 秒
- W03 W04 W05 W06 W10 W11 W12 · 创建、冲突、重发和非敏感界面检查 · 5.78 秒
- Q06 Q07 W10 · 列表上下文、刷新失败、乱序响应和末页回退 · 1.88 秒
- W07 W08 U16 · 标签页换号、后退、会话撤销和并发 401 · 2.04 秒
- W08 · 离开站点再后退，同账号新会话和换号均清除上次筛选 · 1.46 秒
- X11 · 明确提交后断开浏览器连接，不盲目重试 · 5.07 秒

[login](primary/base/chromium/chromium-login.png) · [mobile](primary/base/chromium/chromium-mobile.png) · [users](primary/base/chromium/chromium-users.png)

### Webkit 26.0

[运行结果](primary/base/webkit/browser-results.ndjson) · [步骤](primary/base/webkit/browser-steps.ndjson) · [网络请求](primary/base/webkit/browser-webkit.ndjson) · [编号核对](primary/base/webkit/browser-audit.ndjson) · [实际审计](primary/base/webkit/audit.txt) · [故障注入](primary/base/webkit/browser-errors.ndjson) · [断连](primary/base/webkit/browser-stream.ndjson)

- F03 · 从唯一管理员到普通用户全生命周期 · 11.38 秒
- W01 · 外站、协议相对和多重编码返回地址 · 1.65 秒
- W09 · 登录和已认证页面的协议错误、超时、离线、网关及恢复 · 25.15 秒
- W03 W04 W05 W06 W10 W11 W12 · 创建、冲突、重发和非敏感界面检查 · 11.58 秒
- Q06 Q07 W10 · 列表上下文、刷新失败、乱序响应和末页回退 · 4.88 秒
- W07 W08 U16 · 标签页换号、后退、会话撤销和并发 401 · 6.03 秒
- W08 · 离开站点再后退，同账号新会话和换号均清除上次筛选 · 5.11 秒
- X11 · 明确提交后断开浏览器连接，不盲目重试 · 9.29 秒

[login](primary/base/webkit/webkit-login.png) · [mobile](primary/base/webkit/webkit-mobile.png) · [users](primary/base/webkit/webkit-users.png)

### 主验收的扩展装配

- F1 · [结果](primary/extensions/F1/browser-results.ndjson) · [Chromium 请求](primary/extensions/F1/browser-chromium.ndjson) · [WebKit 请求](primary/extensions/F1/browser-webkit.ndjson) · [chromium-a](primary/extensions/F1/chromium-a.png) · [chromium-permissions-1280](primary/extensions/F1/chromium-permissions-1280.png) · [chromium-permissions-1440](primary/extensions/F1/chromium-permissions-1440.png) · [chromium-permissions-390](primary/extensions/F1/chromium-permissions-390.png) · [webkit-a](primary/extensions/F1/webkit-a.png) · [webkit-permissions-1280](primary/extensions/F1/webkit-permissions-1280.png) · [webkit-permissions-1440](primary/extensions/F1/webkit-permissions-1440.png) · [webkit-permissions-390](primary/extensions/F1/webkit-permissions-390.png)
- F2 · [结果](primary/extensions/F2/browser-results.ndjson) · [Chromium 请求](primary/extensions/F2/browser-chromium.ndjson) · [WebKit 请求](primary/extensions/F2/browser-webkit.ndjson) · [chromium-b](primary/extensions/F2/chromium-b.png) · [chromium-editor](primary/extensions/F2/chromium-editor.png) · [webkit-b](primary/extensions/F2/webkit-b.png) · [webkit-editor](primary/extensions/F2/webkit-editor.png)
- F3 · [结果](primary/extensions/F3/browser-results.ndjson) · [Chromium 请求](primary/extensions/F3/browser-chromium.ndjson) · [WebKit 请求](primary/extensions/F3/browser-webkit.ndjson) · [chromium-a](primary/extensions/F3/chromium-a.png) · [chromium-b](primary/extensions/F3/chromium-b.png) · [chromium-editor](primary/extensions/F3/chromium-editor.png) · [chromium-permissions-1280](primary/extensions/F3/chromium-permissions-1280.png) · [chromium-permissions-1440](primary/extensions/F3/chromium-permissions-1440.png) · [chromium-permissions-390](primary/extensions/F3/chromium-permissions-390.png) · [webkit-a](primary/extensions/F3/webkit-a.png) · [webkit-b](primary/extensions/F3/webkit-b.png) · [webkit-editor](primary/extensions/F3/webkit-editor.png) · [webkit-permissions-1280](primary/extensions/F3/webkit-permissions-1280.png) · [webkit-permissions-1440](primary/extensions/F3/webkit-permissions-1440.png) · [webkit-permissions-390](primary/extensions/F3/webkit-permissions-390.png)
- F4 · [结果](primary/extensions/F4/browser-results.ndjson) · [Chromium 请求](primary/extensions/F4/browser-chromium.ndjson) · [WebKit 请求](primary/extensions/F4/browser-webkit.ndjson) · [chromium-b](primary/extensions/F4/chromium-b.png) · [chromium-editor](primary/extensions/F4/chromium-editor.png) · [webkit-b](primary/extensions/F4/webkit-b.png) · [webkit-editor](primary/extensions/F4/webkit-editor.png)

<a id="rbac2"></a>
## 独立复验 · 角色与授权

### Chromium 141.0.7390.37

[运行结果](independent/base/rbac-chromium/browser-results.ndjson) · [步骤](independent/base/rbac-chromium/browser-steps.ndjson) · [网络请求](independent/base/rbac-chromium/browser-chromium.ndjson) · [编号核对](independent/base/rbac-chromium/rbac-audit.ndjson) · [实际审计](independent/base/rbac-chromium/audit.txt)

- RBAC 11.1 · 双会话、独立来源、撤权、到期、身份失效与审计 · 32.70 秒
- RBAC UI02–06 UI11 UI12 · 独立边界样本、并发版本、键盘和 50 人批次 · 4.18 秒

[audit](independent/base/rbac-chromium/chromium-audit.png) · [diff-1280](independent/base/rbac-chromium/chromium-diff-1280.png) · [diff-1440](independent/base/rbac-chromium/chromium-diff-1440.png) · [diff-390](independent/base/rbac-chromium/chromium-diff-390.png) · [events-1280](independent/base/rbac-chromium/chromium-events-1280.png) · [events-1440](independent/base/rbac-chromium/chromium-events-1440.png) · [events-390](independent/base/rbac-chromium/chromium-events-390.png) · [other-sources](independent/base/rbac-chromium/chromium-other-sources.png) · [review-1280](independent/base/rbac-chromium/chromium-review-1280.png) · [review-1440](independent/base/rbac-chromium/chromium-review-1440.png) · [review-390](independent/base/rbac-chromium/chromium-review-390.png) · [revoke-impact](independent/base/rbac-chromium/chromium-revoke-impact.png) · [scopes](independent/base/rbac-chromium/chromium-scopes.png) · [subjects-1280](independent/base/rbac-chromium/chromium-subjects-1280.png) · [subjects-1440](independent/base/rbac-chromium/chromium-subjects-1440.png) · [subjects-390](independent/base/rbac-chromium/chromium-subjects-390.png)

| 顺序 | 完成的关键动作 |
| ---: | --- |
| 1 | 01 · S0 单一管理员，乙管和四名普通账号完成设密，无授权的林只看本人 |
| 2 | 02 · 依赖联动、按操作绑定范围，原会话读甲乙且仅能编辑甲 |
| 3 | 03 · 双读取来源去重、模拟与实际一致、取消撤销零写入、撤销只影响一条 |
| 4 | 04 · 暂停恢复、真实截止、停启角色、移除和重新加入不复权 |
| 5 | 05 · 升降、禁用、恢复、强退、重置和改密，始终保留可用管理员 |
| 6 | 06 · 按接收方、批次、时间、请求及操作编号定位变更和拒绝 |
| 7 | UI12 · 键盘新建、关联、预览和取消恢复焦点 |
| 8 | UI02 UI06 · 跨会话冲突保留草稿，重读后显式提交，复制不带成员，取消删除 |
| 9 | UI04 UI11 · 跨页勾选、清空、50 人上限和三个视口 |
| 10 | UI05 UI12 · 仅用键盘搜索候选、移除条件，返回草稿、预览、取消和确认 |

### Webkit 26.0

[运行结果](independent/base/rbac-webkit/browser-results.ndjson) · [步骤](independent/base/rbac-webkit/browser-steps.ndjson) · [网络请求](independent/base/rbac-webkit/browser-webkit.ndjson) · [编号核对](independent/base/rbac-webkit/rbac-audit.ndjson) · [实际审计](independent/base/rbac-webkit/audit.txt)

- RBAC 11.1 · 双会话、独立来源、撤权、到期、身份失效与审计 · 43.05 秒
- RBAC UI02–06 UI11 UI12 · 独立边界样本、并发版本、键盘和 50 人批次 · 12.12 秒

[audit](independent/base/rbac-webkit/webkit-audit.png) · [diff-1280](independent/base/rbac-webkit/webkit-diff-1280.png) · [diff-1440](independent/base/rbac-webkit/webkit-diff-1440.png) · [diff-390](independent/base/rbac-webkit/webkit-diff-390.png) · [events-1280](independent/base/rbac-webkit/webkit-events-1280.png) · [events-1440](independent/base/rbac-webkit/webkit-events-1440.png) · [events-390](independent/base/rbac-webkit/webkit-events-390.png) · [other-sources](independent/base/rbac-webkit/webkit-other-sources.png) · [review-1280](independent/base/rbac-webkit/webkit-review-1280.png) · [review-1440](independent/base/rbac-webkit/webkit-review-1440.png) · [review-390](independent/base/rbac-webkit/webkit-review-390.png) · [revoke-impact](independent/base/rbac-webkit/webkit-revoke-impact.png) · [scopes](independent/base/rbac-webkit/webkit-scopes.png) · [subjects-1280](independent/base/rbac-webkit/webkit-subjects-1280.png) · [subjects-1440](independent/base/rbac-webkit/webkit-subjects-1440.png) · [subjects-390](independent/base/rbac-webkit/webkit-subjects-390.png)

| 顺序 | 完成的关键动作 |
| ---: | --- |
| 1 | 01 · S0 单一管理员，乙管和四名普通账号完成设密，无授权的林只看本人 |
| 2 | 02 · 依赖联动、按操作绑定范围，原会话读甲乙且仅能编辑甲 |
| 3 | 03 · 双读取来源去重、模拟与实际一致、取消撤销零写入、撤销只影响一条 |
| 4 | 04 · 暂停恢复、真实截止、停启角色、移除和重新加入不复权 |
| 5 | 05 · 升降、禁用、恢复、强退、重置和改密，始终保留可用管理员 |
| 6 | 06 · 按接收方、批次、时间、请求及操作编号定位变更和拒绝 |
| 7 | UI12 · 键盘新建、关联、预览和取消恢复焦点 |
| 8 | UI02 UI06 · 跨会话冲突保留草稿，重读后显式提交，复制不带成员，取消删除 |
| 9 | UI04 UI11 · 跨页勾选、清空、50 人上限和三个视口 |
| 10 | UI05 UI12 · 仅用键盘搜索候选、移除条件，返回草稿、预览、取消和确认 |

<a id="user2"></a>
## 独立复验 · 用户与登录

### Chromium 141.0.7390.37

[运行结果](independent/base/chromium/browser-results.ndjson) · [步骤](independent/base/chromium/browser-steps.ndjson) · [网络请求](independent/base/chromium/browser-chromium.ndjson) · [编号核对](independent/base/chromium/browser-audit.ndjson) · [实际审计](independent/base/chromium/audit.txt) · [故障注入](independent/base/chromium/browser-errors.ndjson) · [断连](independent/base/chromium/browser-stream.ndjson)

- F03 · 从唯一管理员到普通用户全生命周期 · 7.98 秒
- W01 · 外站、协议相对和多重编码返回地址 · 0.80 秒
- W09 · 登录和已认证页面的协议错误、超时、离线、网关及恢复 · 25.27 秒
- W03 W04 W05 W06 W10 W11 W12 · 创建、冲突、重发和非敏感界面检查 · 5.03 秒
- Q06 Q07 W10 · 列表上下文、刷新失败、乱序响应和末页回退 · 2.00 秒
- W07 W08 U16 · 标签页换号、后退、会话撤销和并发 401 · 2.15 秒
- W08 · 离开站点再后退，同账号新会话和换号均清除上次筛选 · 1.30 秒
- X11 · 明确提交后断开浏览器连接，不盲目重试 · 4.37 秒

[login](independent/base/chromium/chromium-login.png) · [mobile](independent/base/chromium/chromium-mobile.png) · [users](independent/base/chromium/chromium-users.png)

### Webkit 26.0

[运行结果](independent/base/webkit/browser-results.ndjson) · [步骤](independent/base/webkit/browser-steps.ndjson) · [网络请求](independent/base/webkit/browser-webkit.ndjson) · [编号核对](independent/base/webkit/browser-audit.ndjson) · [实际审计](independent/base/webkit/audit.txt) · [故障注入](independent/base/webkit/browser-errors.ndjson) · [断连](independent/base/webkit/browser-stream.ndjson)

- F03 · 从唯一管理员到普通用户全生命周期 · 10.64 秒
- W01 · 外站、协议相对和多重编码返回地址 · 1.73 秒
- W09 · 登录和已认证页面的协议错误、超时、离线、网关及恢复 · 24.89 秒
- W03 W04 W05 W06 W10 W11 W12 · 创建、冲突、重发和非敏感界面检查 · 11.32 秒
- Q06 Q07 W10 · 列表上下文、刷新失败、乱序响应和末页回退 · 3.00 秒
- W07 W08 U16 · 标签页换号、后退、会话撤销和并发 401 · 7.02 秒
- W08 · 离开站点再后退，同账号新会话和换号均清除上次筛选 · 3.83 秒
- X11 · 明确提交后断开浏览器连接，不盲目重试 · 7.79 秒

[login](independent/base/webkit/webkit-login.png) · [mobile](independent/base/webkit/webkit-mobile.png) · [users](independent/base/webkit/webkit-users.png)

### 独立复验的扩展装配

- F1 · [结果](independent/extensions/F1/browser-results.ndjson) · [Chromium 请求](independent/extensions/F1/browser-chromium.ndjson) · [WebKit 请求](independent/extensions/F1/browser-webkit.ndjson) · [chromium-a](independent/extensions/F1/chromium-a.png) · [chromium-permissions-1280](independent/extensions/F1/chromium-permissions-1280.png) · [chromium-permissions-1440](independent/extensions/F1/chromium-permissions-1440.png) · [chromium-permissions-390](independent/extensions/F1/chromium-permissions-390.png) · [webkit-a](independent/extensions/F1/webkit-a.png) · [webkit-permissions-1280](independent/extensions/F1/webkit-permissions-1280.png) · [webkit-permissions-1440](independent/extensions/F1/webkit-permissions-1440.png) · [webkit-permissions-390](independent/extensions/F1/webkit-permissions-390.png)
- F2 · [结果](independent/extensions/F2/browser-results.ndjson) · [Chromium 请求](independent/extensions/F2/browser-chromium.ndjson) · [WebKit 请求](independent/extensions/F2/browser-webkit.ndjson) · [chromium-b](independent/extensions/F2/chromium-b.png) · [chromium-editor](independent/extensions/F2/chromium-editor.png) · [webkit-b](independent/extensions/F2/webkit-b.png) · [webkit-editor](independent/extensions/F2/webkit-editor.png)
- F3 · [结果](independent/extensions/F3/browser-results.ndjson) · [Chromium 请求](independent/extensions/F3/browser-chromium.ndjson) · [WebKit 请求](independent/extensions/F3/browser-webkit.ndjson) · [chromium-a](independent/extensions/F3/chromium-a.png) · [chromium-b](independent/extensions/F3/chromium-b.png) · [chromium-editor](independent/extensions/F3/chromium-editor.png) · [chromium-permissions-1280](independent/extensions/F3/chromium-permissions-1280.png) · [chromium-permissions-1440](independent/extensions/F3/chromium-permissions-1440.png) · [chromium-permissions-390](independent/extensions/F3/chromium-permissions-390.png) · [webkit-a](independent/extensions/F3/webkit-a.png) · [webkit-b](independent/extensions/F3/webkit-b.png) · [webkit-editor](independent/extensions/F3/webkit-editor.png) · [webkit-permissions-1280](independent/extensions/F3/webkit-permissions-1280.png) · [webkit-permissions-1440](independent/extensions/F3/webkit-permissions-1440.png) · [webkit-permissions-390](independent/extensions/F3/webkit-permissions-390.png)
- F4 · [结果](independent/extensions/F4/browser-results.ndjson) · [Chromium 请求](independent/extensions/F4/browser-chromium.ndjson) · [WebKit 请求](independent/extensions/F4/browser-webkit.ndjson) · [chromium-b](independent/extensions/F4/chromium-b.png) · [chromium-editor](independent/extensions/F4/chromium-editor.png) · [webkit-b](independent/extensions/F4/webkit-b.png) · [webkit-editor](independent/extensions/F4/webkit-editor.png)

## 专项复查

**supplement/access**

[chromium-a-check005](supplement/access/chromium-a-check005.png) · [chromium-a-check006](supplement/access/chromium-a-check006.png) · [chromium-b-check005](supplement/access/chromium-b-check005.png) · [chromium-b-check006](supplement/access/chromium-b-check006.png) · [cross](supplement/access/cross.ndjson) · [http](supplement/access/http.ndjson) · [module](supplement/access/module.ndjson) · [portal](supplement/access/portal.ndjson) · [result](supplement/access/result.ndjson) · [webkit-a-check005](supplement/access/webkit-a-check005.png) · [webkit-b-check005](supplement/access/webkit-b-check005.png)

**supplement/focus**

[chromium-guard](supplement/focus/chromium-guard.png) · [chromium-revoked](supplement/focus/chromium-revoked.png) · [http](supplement/focus/http.ndjson) · [monitor](supplement/focus/monitor.ndjson) · [webkit-guard](supplement/focus/webkit-guard.png) · [webkit-revoked](supplement/focus/webkit-revoked.png)

**supplement/idle**

[chromium-idle](supplement/idle/chromium-idle.png) · [idle](supplement/idle/idle.ndjson) · [webkit-idle](supplement/idle/webkit-idle.png)

**independent/extra-results**

[chromium-disabled](independent/extra-results/chromium-disabled.png) · [chromium-editor](independent/extra-results/chromium-editor.png) · [chromium-unknown](independent/extra-results/chromium-unknown.png) · [edge-repeat](independent/extra-results/edge-repeat.ndjson) · [edge](independent/extra-results/edge.ndjson) · [editor-content-type](independent/extra-results/editor-content-type.ndjson) · [editor-mime](independent/extra-results/editor-mime.ndjson) · [editor-typed](independent/extra-results/editor-typed.ndjson) · [http](independent/extra-results/http.ndjson) · [late](independent/extra-results/late.ndjson) · [reviewer-ui](independent/extra-results/reviewer-ui.ndjson) · [reviewer](independent/extra-results/reviewer.ndjson) · [webkit-disabled](independent/extra-results/webkit-disabled.png) · [webkit-editor](independent/extra-results/webkit-editor.png) · [webkit-unknown](independent/extra-results/webkit-unknown.png)

**independent/extra-results/moduleA**

[http](independent/extra-results/moduleA/http.ndjson) · [review-A-chromium-retired](independent/extra-results/moduleA/review-A-chromium-retired.png) · [review-A-webkit-retired](independent/extra-results/moduleA/review-A-webkit-retired.png) · [review-A](independent/extra-results/moduleA/review-A.ndjson)

**independent/mg04-results**

[transition](independent/mg04-results/transition.ndjson)
