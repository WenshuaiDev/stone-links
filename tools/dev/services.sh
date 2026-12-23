#!/bin/sh
set -eu
. ./tools/lib/common.sh
. ./tools/lib/compose.sh
development_project
check_project

case "$1" in
  down)
    compose down
    printf '项目 %s 已停止，数据卷与密钥已保留。\n' "$PROJECT" ;;
  logs)
    case "${SERVICE:-}" in
      '') compose logs --tail=100 --follow ;;
      server|web|postgres|redis) compose logs --tail=100 --follow "$SERVICE" ;;
      *) fail 'SERVICE 可选 server、web、postgres 或 redis。' ;;
    esac ;;
  status)
    compose ps -a --format 'table {{.Service}}\t{{.Status}}'
    [ -n "$(compose ps -q --status running server)" ] || fail '后端未运行，请先执行 make dev。'
    # Check the browser-facing proxy as well as the server, database and Redis.
    retries=0
    if [ "${2:-}" = --wait ]; then retries=24; fi
    compose exec -T web node -e '
      async function probe() {
        for (let i = 0; i <= Number(process.argv[1]); i++) {
          if (i > 0) await new Promise(resolve => setTimeout(resolve, 1000))
          try {
            const r = await fetch("http://127.0.0.1:5173/readyz", {signal: AbortSignal.timeout(3000)})
            if (r.ok && (await r.text()).trim() === "ready") return
          } catch {}
        }
        process.exitCode = 1
      }
      probe()' "$retries" || fail '开发服务未就绪，请用 make logs 检查前后端、数据库和 Redis。'
    accounts=$(compose exec -T server /server status)
    address=$(compose port web 5173)
    printf '\nStone Links · 已就绪\n访问地址  http://%s\n%s\n' "$address" "$accounts"
    if [ "$accounts" = 'users=0 maintainers=0' ]; then
      printf '首次使用，请执行 ./stone create admin 创建首位超级管理员。\n'
    fi ;;
  *) fail '开发操作仅支持 status、logs 和 down。' ;;
esac
