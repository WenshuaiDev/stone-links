# 运行环境清理和留存

上海时间 2026-12-22 19:24:29。在本轮项目名范围内，验收容器、隔离网络、数据卷与凭据卷残留均为 0。 [检查结果](baseline/runtime.tsv) 来自 Docker 的容器、卷和网络清单，按任务生成的项目名过滤。未调用全局清理命令。

- [独立复验者](independent/cleanup.txt) 按项目检查主流程和补测项目，并 [清理预演余卷](independent/legacy-cleanup.txt)。数据库备份仅在临时 PostgreSQL 容器内流转。服务凭据、浏览器会话及测试密钥由一次性容器和专用卷管理。
- 交付物为当前工作区、同目录的验收记录与本证据包。由项目维护者决定归档期限。正式发布与 Git 提交另行办理。
- [镜像清单](baseline/images.tsv) 记载清理前的标签及内容 ID。[逐项处置和责任人](baseline/image-disposition.tsv)中，仅保留本次专用标签下 stone-links-server 和 stone-links-web 的 slrbacmain2-release 两个正式构建，用于本地复验。通用 rbac 开发与联调标签不在专用标签清理范围内。基础镜像与已有 stoneauth-go-mod、stoneauth-go-build、stoneauth-buf 开发缓存由本机开发环境管理。
- 运行记录和补测脚本均在单一任务临时目录 $TASK，即工作区 Runtime/scratch 下的 2026-12-22-stone-links-rbac.ibg7Oa。原始日志及复验脚本由主智能体保留用于追查。清理对象只限本次创建且可重新生成的临时文件和专用构建标签，不清空个人或其他项目的卷、镜像及缓存。
