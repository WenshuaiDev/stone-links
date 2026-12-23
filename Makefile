SHELL := /bin/sh
.DEFAULT_GOAL := help

.PHONY: help dev status logs down generate check test test-integration test-contract test-e2e test-performance build verify

help:
	@printf '%s\n' 'Stone Links' '' \
	  '日常开发' \
	  '  make dev                构建并启动完整系统，自动迁移和同步权限' \
	  '  make status             检查服务、就绪状态和账号' \
	  '  make logs               跟踪日志，可选 SERVICE=server|web|postgres|redis' \
	  '  make down               停止服务，保留本地数据和密钥' \
	  '  make help               显示本帮助' '' \
	  '代码开发与检查' \
	  '  make generate           从 api/ 生成 Go 和 TypeScript 代码' \
	  '  make check              检查生成物、规范、类型和单元测试' \
	  '  make test               运行后端和前端单元测试' '' \
	  '专项测试（隔离环境）' \
	  '  make test-integration   PostgreSQL 和 Redis 集成测试' \
	  '  make test-contract      全系统接口契约、授权与错误响应' \
	  '  make test-e2e           双浏览器场景及开发与运维回归' \
	  '  make test-performance   全系统性能与负载测试' '' \
	  '构建与交付' \
	  '  make build              构建完整生产镜像' \
	  '  make verify             全流程验收并生成报告' '' \
	  '首次创建超级管理员请执行 ./stone create admin，其他维护命令见 ./stone help'

dev:
	@sh tools/dev/start.sh

status logs down:
	@sh tools/dev/services.sh $@

generate:
	@sh tools/build/generate.sh generate

check test:
	@sh tools/check/check.sh $@

test-integration test-contract test-e2e test-performance:
	@sh tools/test/run.sh $@

build:
	@sh tools/build/build.sh

verify:
	@sh tools/check/verify.sh
