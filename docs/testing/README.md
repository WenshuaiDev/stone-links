# 测试与交付验收

## 选择测试

在仓库根目录运行命令。测试使用独立的 Docker 项目、网络、数据库、Redis 和凭证，不读取本地开发库或部署环境文件。测试结束后自动回收本轮容器、网络和数据卷，Go、Buf 和镜像构建缓存可供复用。

| 命令 | 验证范围 |
| --- | --- |
| `make check` | 双端生成物重复生成和漂移检查、Buf lint、gofmt、Go vet、Oxlint、严格类型检查，以及 `make test` |
| `make test` | Go 单元、竞态与架构负例，前端 Vitest 单元测试 |
| `make test-integration` | 空库迁移、事务、权限、并发与故障，包含设备策略和设备业务。启动前核对 PostgreSQL 与 Redis 的独占实例标识 |
| `make test-contract` | TLS 下 43 个身份和 148 个设备方法的生成客户端成功与拒绝响应、范围、目录、资料、Excel 和审计 |
| `make test-e2e` | Chromium 和 WebKit 下的账号、角色、响应式布局与设备页面，以及双开发项目隔离、恢复和故障演练 |
| `make test-performance` | 账号和授权负载，原设备和采集各三轮五分钟负载，目录细分、启用、补关联、导入、导出、中断恢复与三用户文件处理及恢复校验 |
| `make build` | 构建一套正式服务端和 Web 镜像，核对 CLI、版本和产物。可用 `STONE_TAG` 标识交付批次 |
| `make verify` | 全部检查、架构实验、生产镜像与统一报告。任一阶段失败均返回非零状态 |

需要重做单个采集场景时，在仓库根目录使用下列入口。每次使用新的镜像标签和新证据目录。指定编号只产生诊断结果。`make verify` 忽略该筛选，始终执行整套。

| 入口举例 | 可选编号 |
| --- | --- |
| `ACQUISITION_CASE=K04 make test-integration` | K01～K08、T11、V01/K10、A07/A13、F47，斜线连接的同组复跑 |
| `ACQUISITION_CASE=W10 make test-contract` | S、M、C、I、W、T、A 各编号及 K02、K03、K05、K08、K09、K10、V07。V06 单独运行全部设备契约对照 |
| `ACQUISITION_CASE=V03 make test-e2e` | V02～V05、K09，分别跑两个引擎，K09 还要用接口入口核对丢失响应及清理 |
| `ACQUISITION_CASE=V08 make test-performance` | V08 只跑采集读负载，V09 加上空闲和读取负载下的写入 |
| `make verify` | V10、V11、V12 依赖完整回归、冷构建和原始证据，须在冻结交付中执行 |

## 超级管理员回归

合并超级管理员后，按以下条件复核[设备目录规格](../specifications/2026-12-23-设备类型、型号管理与设备关联开发规格说明书.md)的 F42、A01。空库有 51 项设备动作，普通授权可配置 9 类范围，另有托管专用的「全部目标组」，共 10 类。普通开户模板和平台管理员没有默认业务权限。首位超级管理员通过托管角色获得 29 项身份动作和全部 51 项设备动作。原设备验收记录中的 9 类范围与首位账号结果对应当时的独立版本。

- `make test-integration` 覆盖隔离库安装、回退及重装，空库并发创建、托管授权保护、目录升级回滚、超过 100 项的业务权限、交接与并发重置、普通账号原有授权和会话。
- `make test-contract` 和 `make test-e2e` 检查首位用户与普通账号的设备访问差异、只读角色、交接审计、重新登录及备份恢复。
- `make verify` 另外在 F0～F5 各阶段比较用户权限目录与当前持有人的实际权限。重装时确认普通授权仍需重配，托管授权覆盖新代次。正式镜像从空库走完创建和设备访问，再用新建普通账号核对拒绝响应。

## 采集通道、指标和接线

[采集规格](../specifications/2026-12-24-设备采集通道、传感器关联与采集指标管理开发规格说明书.md)的 108 个编号跨多个阶段。测试样本按编号在独立库从正式入口建档。空库和旧的四台、七台、300 台样本均不混入采集用例。

- `make test-integration` 执行 K01～K08 的事务、约束、锁等待、故障和回滚分支，另有迁移、授权及退役测试。每条集成分支核验独立实例或隔离模式。K08 含真实等待，勿缩短至只模拟时间。
- `make test-contract` 先核 43 个身份和 148 个设备方法。X01～X34 与原 D、N 方法共用[独立方法对照](../../tests/contract/device/contract.mjs)、生成客户端和真实 TLS 代理。随后分 93 个项目跑 S、M、C、I、W、T、A 全部用例，K02、K03、K05、K08、K09、K10 和 V07。每例在新的 Chromium 上下文中重开，核对可见操作、受限字段和请求。每个编号单独保留 `device/acquisition/<编号>/`，按 `fixture.json` 的实物与岗位，关联 `exchanges.ndjson` 的脱敏输入、预期和实际响应，核对 `before.json`、`after.json`、`audit.txt` 以及 `page.json`、`reopened.png`。单例诊断可用 `ACQUISITION_CASE=S01 make test-contract` 或替换为上述编号。单例不形成全量报告。
- `make test-e2e` 在 Chromium、WebKit 分别新建 V02、V03、V04、V05 和 K09 样本。检查同一仪器的通道、实际输出、反向接线、换件边界、权限撤回、待核对和恢复。视口和高像素密度测试仅覆盖浏览器模拟。
- `make test-performance` 先跑原负载，在独立项目执行 V08、V09。100 台 × 32 路、6400 个指标、5200 个接线段，以数据库组 ID 核实可见性。每轮 10 个登录账号预热 30 秒，再测至少 300 秒，共三轮。比较 20 和 100 行的关联 SQL 次数。空闲和读取负载下各测 20 组写入，单独统计预览与提交时延、数据库耗时、事件及回执数。
- `make verify` 复用同一冻结源码和正式镜像。共存场景比对卸载前、卸载后、重装后的通道、指标、实物和接线 ID。V11 在四份隔离副本分别删除身份、设备、X33 和 Chromium V03 证据，必须由同一报告校验器逐项拒绝。首位账号共 80 项有效动作，普通角色不会随目录更新自动获得采集权限。

## 完整验收

给 Docker 分配至少 4 个 CPU，建议 8 GiB 以上内存。首次构建还需下载浏览器和系统依赖。负载测试期间避免同机并行压测。只需要运行 `make verify`。所有生成、编译和验证工具都在容器中。

1. 检查 Docker、冻结输入和权限位，核对跨模块依赖，在隔离副本内执行代码检查与集成测试。
2. 从排除测试输入的生产构建上下文执行一次冷构建，记录两份镜像 ID。后续接口、浏览器、性能和发布检查复用这对镜像。
3. 在不同空库执行接口、浏览器、开发隔离与运维场景。模拟部署和开发容器删除后只留数据卷的情形，核验互相误选同名项目时会阻止写入。每个场景单独回收数据。
4. 在测试专属构建中执行示例 A、B 接入矩阵 F0～F5、重装、设备共存与退役，以及追加普通内置角色的实验。正式代码不会因为测试场景而切换入口。
5. 运行性能测试，检查镜像层、依赖、数据表、目录、CLI 和正式路由，核对原件与副本摘要。用故意漏掉接口的对照确认报告能拒绝缺失证据。

## 证据目录

完整验收会显示并保留输出目录。单项测试默认清理临时输出。需要保存单项结果时，将 `EVIDENCE_DIR` 设置为新的绝对路径。多轮运行分别指定不同目录和镜像标签，避免覆盖。对结果目录按内部制度限制访问，禁止提交凭证、真实业务数据或未经检查的日志。

| 文件或目录 | 内容 |
| --- | --- |
| `report.json`、`stages.tsv`、`stages/` | 统一结果、用例数量、阶段耗时、镜像 ID 和各阶段日志 |
| `frozen.json`、`images.txt` | 输入路径、模式、摘要及实际使用的镜像 ID |
| `integration/`、`contract/`、`rbac/`、`security/`、`boundaries/` | Go 集成结果、身份接口和权限检查 |
| `device/api/` | 真实 TLS 请求号、逐项断言、授权矩阵、失败清单、工作簿比对和文件校验 |
| `device/acquisition/<编号>/` | `case.json`、`fixture.json`、`rpc.ndjson`、`before.json`、`after.json`、审计、重开页面和恢复对照 |
| `device/acquisition-chromium/`、`device/acquisition-webkit/` | 浏览器步骤、截图、逐项身份和现场结果 |
| `device/acquisition-load/` | `truth.json`、`sql.ndjson`、`queries.json`、`read-samples.ndjson`、`reads.ndjson`、`writes.ndjson` 及环境 |
| `omissions/` | V11 的四份证据副本和缺失检查结果 |
| `device/performance/` | `v09.ndjson` 三轮时延、`v08-*.ndjson` SQL 与等待、`v09-links.ndjson` 批次、`v10*.txt` 恢复对照及 `v10.ndjson` 资源 |
| `chromium/`、`webkit/`、`rbac-*/`、`layout-*/`、`device/` | 浏览器记录、视口截图、设备 API、工作簿和设备负载结果 |
| `performance/`、`authorization/`、`operations/` | 账号、权限性能数据与运维演练记录 |
| `extensions/`、`coexistence/`、`third-role/` | 样例安装、重装、跨模块和角色实验 |
| `release/`、`release.log`、`go-deps.txt`、`go-imports.txt`、`runtime-npm.json` | 生产启动、依赖与部署核验 |

CI 调用同一个 [make verify](../../.github/workflows/verify.yml)。历史报告保留原来的路径、命令和签收记录。旧报告中位于 docs 根目录的规格现收录在 [specifications](../specifications/)，响应式布局方案在 [architecture](../architecture/)。
