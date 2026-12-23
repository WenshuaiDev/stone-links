# Stone Links

Stone Links 用于管理用户、角色、授权和设备。设备管理包含类型树、型号库、公共技术资料、实物台账和设备组。开发、测试和发布使用同一套业务模块，账号的有效权限决定页面入口和可操作的数据。

## 技术栈

后端使用 Go、Kratos v3、GORM、Goose、PostgreSQL 和 Redis。前端使用 React、TypeScript、Vite 和 pnpm。接口由 Proto 定义，Buf 生成前后端代码。

## 快速开始

启动 Docker，进入仓库根目录。本机需要 Make、POSIX shell、BuildKit 和支持 `!override` 的 Docker Compose 2.24.4 或更高版本。首次构建需要访问镜像源、Go 模块和 npm 注册表。开发环境由容器准备运行依赖和密钥，无需创建 `.env`。

```sh
make dev
```

看到就绪提示后，空库首次使用时执行一次以下命令。

```sh
./stone create admin
```

按提示输入用户名、姓名和两遍密码。密码为 15 至 128 个字符，输入时不回显。系统没有默认账号或密码。打开 [本机站点](http://127.0.0.1:5173) 登录。

首位账号可以管理平台，设备操作需要单独授权。要体验设备登记，请按[首次授权示例](docs/development/README.md#登记第一台设备)创建操作员。

## 常用命令

| 场景 | 命令 |
| --- | --- |
| 列出命令 | `make` 或 `make help` |
| 启动或更新开发环境 | `make dev` |
| 检查运行状态、跟踪日志 | `make status`、`make logs` |
| 停止服务并保留数据和密钥 | `make down` |
| 生成接口代码 | `make generate` |
| 本地检查、单独运行单元测试 | `make check`、`make test` |
| 集成与接口测试 | `make test-integration`、`make test-contract` |
| 浏览器及性能测试 | `make test-e2e`、`make test-performance` |
| 构建生产镜像、完整验收 | `make build`、`make verify` |
| 查看系统维护命令 | `./stone help` |

## 项目目录

- [api](api/) 定义接口，[server](server/) 和 [web](web/) 实现后端与前端。
- [deploy](deploy/) 存放容器构建与部署配置，[tools](tools/) 执行工程任务。
- [tests](tests/) 存放跨服务测试，Go 和前端专属用例分别在 [server/tests](server/tests/) 和 [web/tests](web/tests/)。
- [docs](docs/) 存放项目文档与历史验收资料。

## 开发流程

前端源码支持热更新。修改 Go、迁移或权限定义后重跑 `make dev`。变更 Proto 后先运行 `make generate`。提交前运行 `make check` 及相关专项测试，交付前运行 `make verify`。

## 相关文档

[本地开发](docs/development/README.md) · [工程结构和模块接入](docs/architecture/README.md) · [业务规格](docs/specifications/) · [测试与验收](docs/testing/README.md) · [部署与维护](docs/operations/) · [历史验收](docs/acceptance/)
