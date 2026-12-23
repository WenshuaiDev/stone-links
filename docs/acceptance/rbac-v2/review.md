# 基础底座、依赖和发布边界复核

复核范围为第二次冻结版本的正式构建输入、测试装配及发布层。主智能体逐项审查代码，未参与开发的验收智能体另行在物理副本执行独立检查。检查依据包括接口签名、查询来源、调用方向、编译依赖、装配差异和实际请求。

## 正式入口与业务职责

| 入口 | 实际职责和观察 |
| --- | --- |
| [正式入口](../../../server/cmd/server) 与 [应用装配](../../../server/internal/app) | 生产入口不扫描测试目录。运行版无示例模块清单或按环境加载示例的分支。独立发布验证将两套示例开关传给正式实例，仍无示例 API。 |
| [目录](../../../server/internal/modules/identity/domain/catalog.go) 与 [条件](../../../server/internal/modules/identity/domain/conditions.go) | 目录校验模块名、类别、动作、依赖环及范围能力，摘要包含定义。基础用户范围只解释全部可管理用户、指定 ID 和本人创建。组合器按必要依赖取交集、不同来源取并集，空计划不能编译为无限制集合。 |
| [主体和来源](../../../server/internal/modules/identity/application/resolver.go) 与 [执行入口](../../../server/internal/modules/identity/application/execution.go) | 按主体种类、提供方及局部 ID 确认身份。完整 RPC 名在已注册清单内找权限。读取和写入分别使用快照与受保护事务，遇到失效定义、空计划及递归调用时不进入业务处理器。 |
| [公开端口](../../../server/internal/modules/identity/port/inbound/extension.go) 与 [授权用例](../../../server/internal/modules/identity/application/management.go) | 条件、上下文、动作及计划是通用值，扩展自行处理业务事实。预览以短时引用绑定输入、代次、事实和版本，在事务中复核。程序不从调用方接收查询脚本或任意方法。 |
| [存储适配](../../../server/internal/modules/identity/adapter/outbound/postgres) 与 [正式迁移](../../../server/migrations) | 账号、凭证、角色、授权、条件、审计与迁移账本均属于基础能力。角色代次退役而历史保留。未建立业务资产镜像、通用分组或示例私表。运行账号通过受限视图读取事件。 |
| [契约](../../../api/identity/v2) 与 [公共错误](../../../api/common/v1/error.proto) | 基础服务不包含示例服务、模块对象或业务枚举，外部标识用主体三元组表达。方法总数 44。旧身份角色路径需重新登录并改用专门管理员资格接口。 |
| [默认品牌](../../../web/src/components/Brand.tsx)、[工作台](../../../web/src/app/Shell.tsx) 和 [授权页](../../../web/src/features/access) | 默认显示“管理后台”，站点图片仅接受站内路径。菜单、候选及独立编辑器来自相应注册和当前身份。页面中“所有设备下线”等措辞指登录终端，未引入设备业务、测点和行业对象。 |
| [其他来源](../../../web/src/features/access/OtherSources.tsx) 和 [预览差集](../../../server/internal/modules/identity/application/grant_impact.go) | 详情按主体取得一次实际权限快照，不逐成员请求。仅有限且可比较的用户 ID 声明确切覆盖，动态条件需要按目标再查。期限、范围及操作集合分别说明。 |
| [集合用例](../../../server/tests/integration/authorization_collections_test.go) 与 [示例装配](../../../server/tests/fixtures) | 真实 PostgreSQL 对同一计划检查分组、建议、选择、详情与混合批次。示例 A、B 只在独立装配中访问自己的业务表，底座没有对应私表查询。 |

## 交叉验证

- [后端直接导入](primary/release/go-imports.txt)、[后端依赖闭包](primary/release/go-deps.txt)、[前端生产依赖](primary/release/runtime-npm.json) 与 [构建产物检查](primary/release.txt) 使用隔离的正式输入。发布前重新构建，镜像扫描覆盖运行层的文件名及内容。
- [基础输入](primary/base/frozen.json) 包含生成物、锁、基础测试、构建定义和验证工具。[装配清单](independent/extra-results/stagecheck.json) 单独比较运行装配的 153 个共同核心文件。两种清单用途不同。前者有 225 个受保护输入，后者排除了基础测试及运行装配不需要的文件。
- [主验矩阵](primary/matrix.json) 和 [独立矩阵](independent/matrix.json) 记录安装前后目录版本、描述符和公共结构摘要。F2 使用另一新库，重装在 F4 副本执行，之后回到 F4 的快照继续 F5。保护范围内文件没有增删、内容或模式变化。
- [架构负例](primary/base/test.txt)、[私表、Proto 及保护清单反例](primary/extensions.txt)、[递归查询与参数复验](independent/extra-results/review-overlay.txt)及[实际 SQL](primary/extensions/reinstall/sql-100.json)分别核对静态规则和运行行为。

## 适用边界

这是两个智能体基于本机独立 Docker 环境完成的代码与运行验收。未访问线上环境，没有替代业务方试用、人工运维授权或现场部署审批。性能数据仅代表本次指定样本和主机。
