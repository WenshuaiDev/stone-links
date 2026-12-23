# 测试与交付验收

## 选择测试

在仓库根目录运行命令。测试使用独立的 Docker 项目、网络、数据库、Redis 和凭证，不读取本地开发库或部署环境文件。测试结束后自动回收本轮容器、网络和数据卷，Go、Buf 和镜像构建缓存可供复用。

| 命令 | 验证范围 |
| --- | --- |
| `make check` | 双端生成物重复生成和漂移检查、Buf lint、gofmt、Go vet、Oxlint、严格类型检查，以及 `make test` |
| `make test` | Go 单元、竞态与架构负例，前端 Vitest 单元测试 |
| `make test-integration` | 空库迁移、事务、权限、并发与故障，包含设备策略和设备业务。启动前核对 PostgreSQL 与 Redis 的独占实例标识 |
| `make test-contract` | TLS 下 43 个身份和 114 个设备方法的生成客户端成功与拒绝响应、范围、目录、资料、Excel 和审计 |
| `make test-e2e` | Chromium 和 WebKit 下的账号、角色、响应式布局与设备页面，以及双开发项目隔离、恢复和故障演练 |
| `make test-performance` | 账号和授权负载，设备三轮各五分钟负载，目录细分、启用、补关联、导入、导出、中断恢复与三用户文件处理及恢复校验 |
| `make build` | 构建一套正式服务端和 Web 镜像，核对 CLI、版本和产物。可用 `STONE_TAG` 标识交付批次 |
| `make verify` | 全部检查、架构实验、生产镜像与统一报告。任一阶段失败均返回非零状态 |

## 完整验收

给 Docker 分配至少 4 个 CPU，建议 8 GiB 以上内存。首次构建还需下载浏览器和系统依赖。负载测试期间避免同机并行压测。只需要运行 `make verify`。所有生成、编译和验证工具都在容器中。

1. 检查 Docker、冻结输入和权限位，核对跨模块依赖，在隔离副本内执行代码检查与集成测试。
2. 从排除测试输入的生产构建上下文执行一次冷构建，记录两份镜像 ID。后续接口、浏览器、性能和发布检查复用这对镜像。
3. 在不同空库执行接口、浏览器、开发隔离与运维场景。模拟部署和开发容器删除后只留数据卷的情形，核验互相误选同名项目时会阻止写入。每个场景单独回收数据。
4. 在测试专属构建中执行示例 A、B 接入矩阵 F0～F5、重装、设备共存与退役，以及新增第三个内置角色的实验。正式代码不会因为测试场景而切换入口。
5. 运行性能测试，检查镜像层、依赖、数据表、目录、CLI 和正式路由，核对原件与副本摘要。用故意漏掉接口的对照确认报告能拒绝缺失证据。

## 证据目录

完整验收会显示并保留输出目录。单项测试默认清理临时输出。需要保存单项结果时，将 `EVIDENCE_DIR` 设置为新的绝对路径。多轮运行分别指定不同目录和镜像标签，避免覆盖。对结果目录按内部制度限制访问，禁止提交凭证、真实业务数据或未经检查的日志。

| 文件或目录 | 内容 |
| --- | --- |
| `report.json`、`stages.tsv`、`stages/` | 统一结果、用例数量、阶段耗时、镜像 ID 和各阶段日志 |
| `frozen.json`、`images.txt` | 输入路径、模式、摘要及实际使用的镜像 ID |
| `integration/`、`contract/`、`rbac/`、`security/`、`boundaries/` | Go 集成结果、身份接口和权限检查 |
| `device/api/` | 真实 TLS 请求号、逐项断言、授权矩阵、失败清单、工作簿比对和文件校验 |
| `device/performance/` | `v09.ndjson` 三轮时延、`v08-*.ndjson` SQL 与等待、`v09-links.ndjson` 批次、`v10*.txt` 恢复对照及 `v10.ndjson` 资源 |
| `chromium/`、`webkit/`、`rbac-*/`、`layout-*/`、`device/` | 浏览器记录、视口截图、设备 API、工作簿和设备负载结果 |
| `performance/`、`authorization/`、`operations/` | 账号、权限性能数据与运维演练记录 |
| `extensions/`、`coexistence/`、`third-role/` | 样例安装、重装、跨模块和角色实验 |
| `release/`、`release.log`、`go-deps.txt`、`go-imports.txt`、`runtime-npm.json` | 生产启动、依赖与部署核验 |

CI 调用同一个 [make verify](../../.github/workflows/verify.yml)。历史报告保留原来的路径、命令和签收记录。旧报告中位于 docs 根目录的规格现收录在 [specifications](../specifications/)，响应式布局方案在 [architecture](../architecture/)。
