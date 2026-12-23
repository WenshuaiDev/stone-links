# 后台角色与权限管理验收证据

从[逐项验收记录](../2026-12-22-后台角色与权限管理验收记录.md)查用例编号。需要快速查看甲、乙、丙的委派、撤权与原会话效果时，先打开[连续操作与审计对照](requests.md)。[浏览器导航](browser.md)将主验与独立复验、两个引擎和两套正式流程分开列出。

| 想核实的内容 | 入口 |
| --- | --- |
| 本次验收对应的工作区 | [初始状态](baseline/initial.json)、[第二次冻结](baseline/final2.json)、[逐项变化](baseline/delta.json)、[首轮退回后的修复](baseline/retest.json) |
| 首轮未签收的原因 | [首次结论](review1/rejection.md)、[同一组输入](review1/extra-results/reviewer.ndjson)、[修复后的结果](independent/extra-results/reviewer.ndjson)、[复验说明](defects.md) |
| 双端接口和真实数据 | [44 项接口](baseline/contract.tsv)、[请求明细](primary/base/contract/contract.ndjson)、[真实数据库测试](primary/base/integration/go.txt)、[权限样本](primary/base/rbac/scenarios.ndjson) |
| 请求如何关联审计 | [浏览器记录与审计事件](baseline/browser-audit.tsv)按运行轮次、引擎、请求编号和操作编号定位。同一批次可能有多条事件 |
| 扩展能否独立装卸 | [代码审查](review.md)、[主验](primary/matrix.json)、[独立复验](independent/matrix.json)、[源码及依赖](independent/extra-results/stagecheck.json)、[正式构建](primary/release.txt) |
| 旧库升级和回档 | [独立操作记录](independent/manual.txt)、[实际新旧版本切换](independent/mg04-results/transition.ndjson)、[运维手册](../../operations/2026-12-22-后台角色与权限运行维护.md) |
| 耗时、隔离及清理 | [样本与复算](performance.md)、[脱敏检查](privacy.md)、[保留资源](cleanup.md)、[逐项处置](baseline/image-disposition.tsv) |

## 复跑

按[开发说明](../../../README.md)准备 Docker，从仓库根目录运行 `make verify`。使用全新的输出目录和独立镜像标签。主验和独验分别使用 `slrbacmain2`、`slrbacreview2`。每次都经过基础、扩展、发布三段。完整输出见[主验](primary/verify.txt)和[独验](independent/verify.txt)。浏览器每次使用独立样本，重跑时用户 ID、请求编号、时间戳、耗时及资源名会变化。

归档中的补测脚本是当时使用的文本副本。下表列出各项实际入口。复查这些脚本时，使用独立任务临时目录作为 `$S`，将同组脚本移除末尾的 `.txt` 后放入对应子目录。先按主验标签重新构建各阶段镜像，再从仓库根目录执行。部分脚本直接引用主验标签，需使用独立 Docker 环境，避免与已有标签冲突。测试只使用全新的一次性数据库、卷和隔离网络。

| 目的 | 脚本目录 | 本轮调用 |
| --- | --- | --- |
| 空库和升级后的保护 | [guards](supplement/fresh/scripts/check.sh.txt) | `sh "$S/guards/check.sh" f1 fresh` 和 `sh "$S/guards/check.sh" u1 upgrade` |
| 前台、聚焦和多标签 | [foreground](supplement/focus/scripts/start.sh.txt) | `sh "$S/foreground/start.sh" trial` |
| 真实 30 分钟空闲 | [idle2](supplement/idle/start.sh.txt) | `sh "$S/idle2/start.sh"` |
| 事由边界、双扩展、重迁和范围 | [supplement](supplement/access/scripts/start.sh.txt) | `SUPPLEMENT_TAG=slrbacmain2 sh "$S/supplement/start.sh" complete` |
| 条件变动及批量冲突 | [rebind](supplement/rebind/run.sh.txt) | `SUPPLEMENT_TAG=slrbacmain2 sh "$S/rebind/run.sh" probe` |

## 归档校验

在仓库根目录运行下列命令。第一份清单覆盖新报告和本目录所有文件，第二份只检查用户 V1 原验收材料。清单自身不参与相应的计算。原始日志名以 `.log` 结尾的，归档时改为 `.txt`。原文中的 `$ROOT`、`$TASK` 和 `$HOME` 表示本地目录。

```sh
shasum -a 256 -c docs/acceptance/2026-12-22-后台角色与权限管理验收记录.sha256
shasum -a 256 -c docs/acceptance/验收附件.sha256
```
