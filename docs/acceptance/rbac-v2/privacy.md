# 验收资料脱敏复查

本地使用虚构账号。对交付文本执行 [扫描](baseline/scan.py.txt)，对截图执行本机文字识别并抽查命中画面。只保留摘要、命中类别和结果，不保留识别出来的文本。检查不替代对生产数据的独立保密审核。

| 材料 | 检查和结果 |
| --- | --- |
| 服务、代理、审计及请求 | [S08](primary/base/test-contract.txt) 和 [浏览器阶段](primary/base/test-e2e.txt) 对照受控输入检查输出。归档未见会话值、口令散列、预览引用、授权头值、完整邮箱或带凭据的连接串。 |
| 截图 | [逐图清单](baseline/ocr.tsv) 覆盖 152 张截图。长串提示全部来自 50 人确认页的虚构长姓名。对照数据生成规则以及 [WebKit](primary/base/rbac-webkit/webkit-review-1440.png) 和 [Chromium](independent/base/rbac-chromium/chromium-review-1280.png) 原图，未发现实际凭据。 |
| 发布边界 | [镜像层及入口](primary/release.txt) 与 [独立构建](independent/release.txt) 均完成。仅记录映射、工具版本、摘要和非敏感配置。未归档私钥、证书、真实环境文件、数据库备份或测试秘密卷。 |
| 可追溯性 | 保留请求 ID、操作 ID、授权 ID、主体的测试 ID、版本、结果与故障类别。登录、凭证及预览的原始请求体未收录。脚本按文件名或运行变量引用隔离环境提供的测试值。 |

日志转存为文本并移除终端颜色、行末空白，任务目录、用户主目录和仓库根目录分别显示为 $TASK、$HOME 和 $ROOT。数据库和接口数值不改写。阶段中的预期拒绝以及首轮补测脚本错误见 [缺陷记录](defects.md)。
