# Stone Links

单组织管理后台。可以独立运行，提供账号管理、登录、角色、按操作限定数据范围的授权、实际权限检查和审计。身份接口统一使用 `identity.v1` 和 `/api/v1`。业务约定见[角色与权限规格](docs/2026-12-22-后台角色与权限管理开发规格说明书.md)和[账号与认证规格](docs/2026-12-22-后台用户管理与登录认证开发规格说明书.md)。

## 设备注册与管理

默认入口运行纯后台。需要设备台账、启用与退役、分组、按动作授权、批量处理和 Excel 导入导出时，选择设备装配。首次使用建议在独立开发项目运行下列命令。

```sh
export DEV_PROJECT=stone-devices WEB_PORT=5183 STONE_TAG=local-devices STONE_ENTRY=device
make dev
make status
```

打开[设备开发站点](http://127.0.0.1:5183)，按下文空库流程创建首位账号，再配置设备权限。首位账号无隐含设备授权。服务、CLI、迁移、目录同步和前端应使用同一装配。设备接口前缀为 `/api/device/v1`。详见[设备模块运行维护](docs/operations/2026-12-23-设备模块运行维护.md)和[开发规格](docs/2026-12-23-设备注册与管理开发规格说明书.md)。

## 管理权限和内置角色

开发人员只在 [access 包](server/internal/access/) 维护定义。业务代码用权限常量绑定操作，身份模块负责实际鉴权和范围计算。普通开户按初始清单写入真实绑定，默认提供四项本人服务。首位账号另有覆盖完整账号目录的维护绑定。内置与自定义角色采用同一套范围、期限、暂停和撤销规则。不同绑定的完整来源取并集，依赖在同一绑定内求交。没有有效绑定就没有权限。详见[统一角色授权规格](docs/2026-12-23-统一角色授权与权限判定修复规格说明书.md)。

迁移后的 `catalog` 任务用独立账号 `stone_catalog` 将选定模块的权限、依赖、内置角色及其关联写入 PostgreSQL。内容一致时只校验，业务服务使用 `stone_app`，重启不会写目录。单独同步可执行 `make sync-catalog`。新增复用既有动作的内置角色时，只在 [roles.go](server/internal/access/roles.go) 的清单中声明。移除角色前确认待退役编码集合，用 `RETIRE_ROLES=模块.角色 make sync-catalog` 退役。恢复相同编码后，旧绑定仍需整条重新确认。目录撤下本人资料或退出关联会使旧浏览器会话全部失效。整模块卸载需[明确指定退役模块](docs/operations/2026-12-22-权限扩展接入与卸载.md#安装升级和退出)。

## 开发期约定

按[项目全局约束](AGENTS.md)，首次正式发布前所有 API 固定为 `v1`。各模块都可以破坏性重构，同步修改调用方、生成物和测试，删除旧实现和兼容入口。数据库按当前模型从空库建立，不维护旧开发库的升级路径。

## 从空环境启动

需要 Docker Engine、支持 `!override` 的 Docker Compose 2.24.4 或更高版本、BuildKit、Make 和 POSIX shell。首次构建需能访问镜像源、Go 模块与 npm 注册表。Go、Node、pnpm、Buf、浏览器都在容器中运行。开发与验收使用不同的 Compose 项目。

```sh
make dev
make status
./stone create admin
```

服务就绪后，确认 `make status` 显示 `users=0 maintainers=0`。新环境没有默认账号或密码。`./stone create admin` 会显示当前环境，提示输入用户名、姓名和两遍不回显的密码。密码使用 15 至 128 个 Unicode 码点，首尾空格保留。保存输出的账号 ID 和请求编号，创建成功后即可登录。

已有人开户后，在后台给其他已设密账号绑定角色。用户名和角色名称均不决定权限。系统要求至少一名已启用、已设密的用户通过永久绑定具备[最低维护权限](server/internal/access/roles.go)。恢复命令只重设合格账号的凭证。遇到维护能力缺失，按[运维手册](docs/operations/2026-12-22-后台角色与权限运行维护.md)处理。

### 使用 stone 运维工具

项目根目录的可执行文件 `stone` 在当前 Compose 项目的 `server` 容器中运行同版本的 `/stone`。在项目根目录直接执行 `./stone`，或在当前终端将项目目录加入 PATH 后使用短命令。

```sh
export PATH="$PWD:$PATH"
stone help
stone version
```

开发环境默认选择 `stone-links`。如果启动时自定义了 `DEV_PROJECT`、`WEB_PORT` 或 `STONE_TAG`，请在同一终端用 `export` 保留这些设置。正式环境须同时指定 `DEPLOY_FILE` 和 `DEPLOY_PROJECT`。创建前会核对当前 Compose 的服务配置与运行实例是否一致。

自动化部署可将秘密管理器提供的单行密码通过受保护的标准输入传给 `stone create admin --username ops.first --name 值班管理员`。不要把密码写入参数、环境变量或日志。

### 登录与账号交付

打开 [本机开发站点](http://127.0.0.1:5173)，按以下顺序检查。

1. 管理员登录，进入“用户管理”，创建普通用户。在一次性结果区核对用户名和到期时间，使用单位认可的私密渠道交给本人。
2. 在独立浏览器环境进入“凭证设密”。完成后用新密码登录，检查工作台与个人账号。当前浏览器已登录时须先退出再换号。
3. 管理员分别试用编辑、禁用和启用。禁用、重置密码、强退或缩短本人资料与退出权限的连续覆盖会让原会话失效。其他授权变更在下一次请求生效。强退保留密码。重置需要重新设密。
4. 首位维护人员应创建接替账号，由本人设密后再通过授权向导交接。关闭凭证展示区后无法再取回原文。

`make dev` 在开发环境准备独立密码、密钥和持久卷，启动 PostgreSQL 与 Redis，依次执行建表迁移和权限目录同步，再启动 Go 和 Vite，检查真实就绪状态。仅本机环回启用开发 Cookie。端口占用时可设置 `export WEB_PORT=5174` 后重启，始终使用 127.0.0.1 访问。前端源码支持热更新，Go 代码修改后重跑 `make dev`。

```sh
make migrate
make status
make down
```

停止会保留数据库和本机密钥，Redis 重建后需要重新登录。`make migrate` 和 `make dev` 都会在结构迁移成功后自动同步权限目录。同步失败时，命令返回非零，开发流程停止启动新服务。

如果旧开发库与当前结构不一致，可在原项目目录中用下面的命令切换到全新的开发库。`make down` 保留原卷。记下新项目名，后续终端也使用相同的 `DEV_PROJECT`。新库需要重新创建首位管理员。

```sh
make down
export DEV_PROJECT="stone-links-dev-$(date +%s)"
echo "$DEV_PROJECT"
make dev
./stone create admin
```

## 试用一次委派

1. 管理员创建操作员林、普通账号甲和乙。分别完成设密。林登录时只有本人能力。
2. 在角色管理中建立“资料维护员”，勾选查看和编辑用户资料。核对依赖后预览并保存。
3. 在授权管理选择林、资料维护员。给查看动作选甲和乙，给编辑动作只选甲。核对范围、有效期和事由，预览后确认。
4. 林的原会话现在能看两人，只能改甲。管理员在权限检查页选林、编辑和乙，可查看拒绝说明。撤销这条授权后，林的旧会话失去用户列表权限。
5. 在审计页按操作者、主体或请求编号查变更。遇到提交后断网，先按操作编号核对结果，避免重复写入。

## 开发与验证

新增业务页面可按[响应式页面接入](docs/operations/2026-12-23-响应式页面接入.md)组合导航、筛选、列表与面板。布局标准和验收场景见[前端响应式布局优化方案](docs/2026-12-23-前端响应式布局优化方案.md)。

| 命令 | 内容 |
| --- | --- |
| `make generate` | 从 api 源文件重新生成 Go 消息、Kratos HTTP 绑定和 TypeScript Schema，替换两个 gen 目录 |
| `make check-generated` | 两次全新生成、完整目录比较和五项负向对照，不改工作区 |
| `make lint`、`make typecheck` | Buf、gofmt、Go vet 两种构建、Oxlint、严格 TS |
| `make test` | Go 单元、架构负向测试、竞态检查和 Vitest |
| `make test-integration` | 专属 PostgreSQL 和 Redis，真实约束、锁竞争、限流、故障、空库建表和重复迁移 |
| `make test-contract` | 真实 TS Fetch 和 TLS 接口，按描述符逐项验证全部 RPC、拒绝矩阵、范围与批量变更 |
| `make build` | 构建 Go、Nginx 生产镜像，检查产物 |
| `make test-e2e` | Chromium 和 WebKit 分别从独立空库执行连续业务、权限和响应式布局检查，覆盖断流、恢复和双项目隔离 |
| `make test-performance` | 账号基准与 1 万普通用户、100 个自定义角色、2 万条分散授权，采集耗时与 60 秒回收数据 |
| `make verify-base` | 移除所有可选模块的独立副本，执行双端生成、构建、空库初始化、浏览器主流程和回归 |
| `make verify-extensions` | 检查 F0～F5、重装、应用主体、任务撤权和十万条记录过滤，核对保护清单、schema 和描述符 |
| `make verify-release` | 从排除测试的生产上下文冷构建，扫描依赖和每个镜像层，再启动实际发布镜像 |
| `make verify-device` | 运行独立设备装配、40 个方法、双浏览器、实际工作簿、三轮负载以及设备与 A、B 并存、退役和重装验证 |
| `make verify` | 完整仓库运行四套验证和第三内置角色实验。纯后台物理副本运行前三套验证。失败退出非零，分阶段日志和检查数量保存在证据目录 |

默认串行执行。资源充足时可用 `VERIFY_DEVICE_PARALLEL=1 make verify` 并行运行设备与原有验收，记录资源竞争并分别检查负载结果。请在至少分配 4 vCPU、8 GiB 的独立 Docker 环境运行全量验收，避免同时运行其他负载。首次还要下载 Chromium、WebKit、中文字体和系统依赖。测试阶段使用独立库、卷、网络和端口，不读开发 .env。不同任务同时构建时指定不同的 `STONE_TAG`。单项验证默认清理临时输出，`make verify` 自动保留证据。也可给 `EVIDENCE_DIR` 指定新的绝对路径。对证据执行访问控制并按内部制度归档。

### 单独验证内置角色扩展

在仓库根目录执行以下实验。将 `EVIDENCE_DIR` 设为本次验收目录下尚未创建的绝对路径，示例使用 `$TASK` 指向已创建的验收目录。默认选取单独的本机端口，冲突时可用 `ACCEPTANCE_PORT` 指定空闲端口。

```sh
EVIDENCE_DIR="$TASK/third-role" sh tools/acceptance.sh identity.audit_reader
```

脚本在隔离副本和新建的 Compose 项目中创建用户与自定义角色，仅向 [内置角色声明](server/internal/access/roles.go) 追加一个角色。它对比两次迁移、单独同步及重启前后的数据，在 Chromium 中走完授权向导，用李工的同一会话核对多来源撤销、页面篡改和服务端拒绝，再验证显式退役、同码重装和历史绑定。结束后清理本次项目的容器和卷，保留文件摘要、去除凭证的数据库快照和运行日志。验收角色只存在于实验副本。完整要求见[统一角色授权与权限判定修复规格](docs/2026-12-23-统一角色授权与权限判定修复规格说明书.md)。

## 工程入口

- `api/` 为唯一接口来源。修改 `api/identity/v1/` 后运行 `make generate`，同步更新 Go 与 TypeScript 调用方。`make check-generated` 检查当前定义和生成物的一致性，契约测试核对包名、路径、方法和语义。
- [`server/internal/access/`](server/internal/access/) 集中定义权限和内置角色。身份权限和范围见 [permissions_identity.go](server/internal/access/permissions_identity.go)，内置角色与勾选的权限见 [roles.go](server/internal/access/roles.go)。其他模块在同一个包内按 `permissions_<模块>.go` 分文件声明，仅装配已启用模块。
- `server/internal/modules/identity/` 内含领域规则、端口、用例和内外适配器。HTTP 与 CLI 共用规则。登录用例创建 Redis 会话并在主库复核身份，禁用用例在锁内复核权限并递增认证版本。
- `web/src/` 中 app 管理身份和查询生命周期，features 组织页面动作，lib 处理协议、表单与路由。生成类型在 src/gen。
- `deploy/`、`tools/` 和根目录 Compose 文件提供环境定义和验收命令。测试工具只处理临时夹具。接入和卸载参见[扩展接入指南](docs/operations/2026-12-22-权限扩展接入与卸载.md)。历史资料保留当时的接口与测试记录，见[角色与权限验收记录](docs/acceptance/2026-12-22-后台角色与权限管理验收记录.md)和[账号与认证验收记录](docs/acceptance/2026-12-22-后台用户管理与登录认证验收记录.md)。当前结果以本次 `make verify` 为准。
