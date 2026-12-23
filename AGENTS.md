# Stone Links 开发约定

## 全项目开发期版本约束

- 当前处于首次正式发布前的开发阶段。所有对外 API 始终使用 `v1`，不因功能迭代或破坏性变更升版。身份接口的唯一来源为 `api/identity/v1/`，Proto 包名 `identity.v1`，HTTP 前缀 `/api/v1`。其他模块沿用各自的 v1 命名空间。工具配置格式、依赖版本、数据并发版本和授权修订号独立于 API 版本。
- 所有模块和每次迭代都允许破坏性重构。直接修改当前接口和实现，同步更新全部调用方、生成物、运维命令、测试和文档。删除被替代的代码，不为旧开发版本保留并行接口、别名、转接层、双读双写或回退分支，不以旧版接口基线阻止修改。
- 数据库以当前模型为准。结构不兼容时直接整理建库迁移，从空库重建，不维护旧开发库的数据转换和跨版本升级链。使用可丢弃的开发库或隔离验证库，不在服务启动时自动清库。保留当前模型需要的事务、权限约束、审计和重复执行验证。

## 开发与交付

- 在本机先读 /Users/hijacker/Work/AGENTS.md。所有中间文件放入同一份日期前缀的任务临时目录。
- 技术栈为 Go、Kratos v3、GORM、Goose、PostgreSQL、Redis、React、TypeScript、Vite 和 pnpm。接口只改 api 下的 Proto，通过 make generate 更新双端。不得手改生成文件。
- Stone Links 有一套正式入口，所有业务模块由 server/internal/assembly/assembly.go 和 web/src/main.tsx 注册。开发、测试和发布使用相同的正式功能，示例与退役演练仅在隔离测试中构建。
- 在根目录用 Docker 执行 make dev、make status、make logs 和 make down。首次空库用 ./stone create admin，维护操作见 ./stone help。make 或 make help 显示工程命令。开发命令禁止操作正式环境。
- 工程脚本归 tools，容器配置归 deploy，跨服务用例归 tests，语言专属测试归 server/tests 和 web/tests。复用公共环境与调度，禁止按业务模块复制整套工程流程。
- 修改后运行 make check 和相关的 make test-integration、make test-contract、make test-e2e 等专项测试。发布前运行 make verify。详见 README 和 docs/testing/README.md。
- 不提交 .env、密钥、口令、令牌或含敏感值的测试附件。正式部署和恢复由具备部署权限的维护人员执行。后台管理员负责账号交付，项目联系人见工作区系统台账。
- 分支按 /Users/hijacker/Work/Develop/docs/2026-12-02-Git分支命名规范.md 命名，禁止 codex/ 前缀。跨模块、权限和迁移变更由主智能体按 multi-agent-delivery 技能分工，完成后交未参与实施的验收者独立复核。
