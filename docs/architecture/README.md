# 工程结构和模块接入

Stone Links 有一套正式业务模块。开发时浏览器连接 Vite，生产时连接 Nginx，两者都将 API 请求交给同一个 Go 服务。PostgreSQL 保存业务与授权数据，Redis 保存会话和临时状态。服务、迁移、目录同步、首位账号命令读取同一份后端模块声明。

## 入口及分工

| 位置 | 职责 |
| --- | --- |
| [Makefile](../../Makefile) | 公开工程命令，默认显示帮助 |
| [stone](../../stone) | 解析维护目标，核对运行配置，执行账号、数据与目录操作 |
| [compose.yaml](../../compose.yaml)、[环境配置](../../deploy/compose/) | 定义服务和卷。开发、测试、生产分别覆盖端口、代理或测试辅助服务 |
| [容器构建](../../deploy/docker/) | 定义服务端、前端、浏览器和生成工具镜像。生产构建白名单排除测试源码 |
| [tools/lib](../../tools/lib/) | 公共日志、Compose、镜像和凭据初始化 |
| [tools/dev](../../tools/dev/)、[tools/ops](../../tools/ops/) | 本地启停、状态与显式维护操作 |
| [tools/build](../../tools/build/)、[tools/check](../../tools/check/) | 生成、构建、代码检查、冻结输入与完整验收调度 |
| [tools/test](../../tools/test/)、[tests](../../tests/) | 前者管理隔离环境和结果收集，后者定义跨服务场景、数据与断言 |

## 新增业务模块

1. 在 `api/<模块>/v1` 定义接口。执行 `make generate`，提交双端生成物和调用方变更。开发期接口统一为 v1。
2. 参考[设备模块](../../server/internal/modules/device/module.go)组织业务规则、持久化和迁移。权限与依赖集中声明在 [access](../../server/internal/access/) 中，业务代码通过公开端口使用身份能力。禁止直接访问其他模块的私有表。
3. 在 [assembly.go](../../server/internal/assembly/assembly.go) 显式注册正式模块，让运行、迁移、就绪检查和目录同步使用相同配置。目录通过 `stone_catalog` 安装，应用以 `stone_app` 运行。
4. 在 `web/src/features/<模块>` 实现页面与权限约束，从 [main.tsx](../../web/src/main.tsx) 注册。页面可见性由用户权限控制，服务端独立验证每次操作。
5. 补充对应的单元、集成、契约和浏览器用例，更新[架构检查](../../tests/architecture/boundaries.py)、发布检查及覆盖清单。复用统一的启动和测试流程。示例扩展、角色变更实验仅在验收副本中运行。

## 新模块如何交给超级管理员

[权限目录](../../server/internal/access/catalog.go)汇总所有适用于用户的动作，生成唯一的系统托管角色。应用专用动作排除在外。每项需要数据范围的用户动作都要声明 `FullScope`，这是一组可以完整覆盖业务对象的无参数条件。全局动作留空。模块独有的全量条件可标记 `ManagedOnly`，普通授权界面和提交接口均不能配置。缺少声明、引用错误或缺少必需条件时，目录装配失败。

以设备成员维护为例，声明「全部设备」和「全部目标组」两个条件，同组同时匹配。普通操作员继续按具体目标组授权。后端调用、数据过滤、预览、审计和异步任务统一使用真实授权的计算结果。

[同步事务](../../server/internal/modules/identity/adapter/outbound/postgres/sync_catalog.go)更新目录、托管角色、现任持有人的授权版本和范围。普通授权沿用原确认规则。开发者需验证原持有人在接入、升级、退役和重装后看到对应资源，同时验证普通账号仍受限。详见[超级管理员规格](../specifications/2026-12-23-超级管理员功能开发规格说明书.md)。

详见[权限扩展接入](../operations/2026-12-22-权限扩展接入与卸载.md)和[响应式页面接入](../operations/2026-12-23-响应式页面接入.md)。
