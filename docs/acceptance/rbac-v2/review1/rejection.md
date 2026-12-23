# 第一版独立复核退回记录

未参与研发的验收者在 2026-12-22 上海时区复核。交接完整路径 466 条，摘要 ec916c25fb500880f44709834aa855312261207bd1ff80e1f2ce73f778c7a1b0。先验见 before.txt 和 delta.txt。18:46:30 在独立树启动带标签 slrbacreview1 的 make verify，日志 verify.log 最终返回 0，三阶段完成。但本版本业务复核发现阻断，工作区已于 18:48 解冻。19:00:53 以原清单再验返回 1，路径清单改变，见 after.txt。

## 业务失败

原复现位于 extra/bounds.mjs 第 30 到 67 行，实测记录见 extra-results/reviewer.ndjson 第 2 行及 extra-results/http.ndjson。固定授予同一主体 G1 可读写 U01 至 U10、G2 只读 U11 至 U30、G3 只读 U05。甲只改 G2 的截止时间，再分别预览撤销 G1 和 G3。预期不增删任何绑定并标明时间变化，撤销影响应区分真实保留来源和范围。

只变期限的 R39 请求 fb1d89eb-d782-4134-a3ed-26b154c6a882 将用户读权限同时列为新增和移除。撤销两条授权时仅提示其他来源仍可能提供操作，不能说明 G3 对 G1 保留了 1 人读取、不会保留编辑，G1 对 G3 仍完全覆盖。定位 server/internal/modules/identity/application/grants.go 的 ReplaceGrant 和撤销预览路径。该缺陷可误导授权确认和撤权判断，影响 R39、AX07、UI06 及签收门槛。验证者未改动业务代码。

## 复验要求

本版不签收 OP10 和 F09。新冻结版本要求用相同输入复测上述三次预览并验证无业务写，另完整复跑两套主流程、扩展矩阵、关键负例及三关。补测首轮 P07 测试客户端未声明响应格式，导致 406，补足 Accept 后 404，见 extra.log、switch.log、switch.exit 及 extra/switch.sh。测试工具的这项修正没有改动产品。
