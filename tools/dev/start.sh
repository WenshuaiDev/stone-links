#!/bin/sh
set -eu
. ./tools/lib/common.sh
. ./tools/lib/compose.sh

stage() {
  current="$1/7  $2"
  step "$current"
}

development_project
# Retirement always requires an explicit maintenance operation.
unset RETIRE_MODULES RETIRE_ROLES
trap 'if [ "$?" -ne 0 ]; then printf "\n启动失败  %s\n请检查上方错误。已启动的服务可用 make logs 查看日志。\n" "$current" >&2; fi' EXIT

stage 1 "检查开发环境 · $PROJECT"
docker info --format '{{.ServerVersion}}' >/dev/null || fail '无法连接 Docker，请确认 Docker 已启动。'
case "$WEB_PORT" in
  0*|*[!0-9]*) fail 'WEB_PORT 应为 1 到 65535 之间的端口号。' ;;
esac
[ "$WEB_PORT" -le 65535 ] || fail 'WEB_PORT 应为 1 到 65535 之间的端口号。'
compose config --quiet || fail '请检查 Compose 配置与版本，要求支持 !override。'
check_project
if command -v lsof >/dev/null 2>&1 && lsof -nP -iTCP:"$WEB_PORT" -sTCP:LISTEN >/dev/null 2>&1; then
  address=$(compose port web 5173 2>/dev/null || :)
  [ "$address" = "127.0.0.1:$WEB_PORT" ] || fail "端口 $WEB_PORT 已被占用，请释放该端口或另设 WEB_PORT。"
fi

stage 2 '构建后端与前端开发镜像'
compose build --quiet server web

stage 3 '准备开发密钥和数据卷，启动 PostgreSQL、Redis'
storage_up

stage 4 '执行数据库迁移'
migrate

stage 5 '同步权限目录与内置角色'
sync_catalog

stage 6 '启动后端与前端'
compose up -d --no-build server web

stage 7 '检查系统就绪状态'
ready
sh tools/dev/services.sh status --wait
