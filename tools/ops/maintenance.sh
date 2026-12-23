# Sourced by the host launcher after resolving its root and deployment paths.
case "$1" in
  create|recover|transfer) [ "${2:-}" = admin ] || fail '请运行 stone help 查看用法。'
    if [ "$1" != create ] && [ "$#" -ne 2 ]; then fail '此命令不接受额外参数。'; fi ;;
  version|--version|migrate|sync-catalog|cleanup|status)
    [ "$#" -eq 1 ] || fail '此命令不接受额外参数。' ;;
  *) fail '命令无效，请运行 stone help 查看用法。' ;;
esac

if [ -n "${DEPLOY_FILE:-}" ]; then
  MODE=production
  PROJECT=$DEPLOY_PROJECT
  OVERLAY=deploy/compose/production.yaml
  [ -r "$DEPLOY_FILE" ] || fail '无法读取部署配置。'
else
  development_project
fi
check_project

# Compose locates containers by project name. Compare the rendered configuration
# with the running server before forwarding any input, including piped secrets.
running=$(compose ps -q --status running server </dev/null)
container=${running%%[[:space:]]*}
case "$1" in
  version|--version)
    if [ -n "$container" ]; then exec docker exec "$container" /stone version; fi
    image=$(compose config --images server | grep '^stone-links-server:')
    exec docker run --rm --pull never --network none --read-only --entrypoint /stone "$image" version ;;
esac
if [ -n "$container" ]; then
  expected=$(compose config --hash server </dev/null)
  actual=$(docker inspect -f '{{index .Config.Labels "com.docker.compose.config-hash"}}' "$container" </dev/null)
  if [ -z "$actual" ] || [ "$expected" != "server $actual" ]; then
    fail "项目 $PROJECT 的运行配置与当前 Compose 配置不符，请核对项目名、配置文件及启动时使用的环境变量。"
  fi
fi
if [ "$MODE" = development ] && [ "$1" != migrate ] && [ "$1" != create ] && [ "$1" != transfer ]; then
  [ -n "$(compose ps -q --status running postgres </dev/null)" ] || fail '开发数据库未运行，请先执行 make dev。'
fi

case "$1" in
  create|transfer)
    [ -n "$container" ] || fail "项目 $PROJECT 的 server 服务未运行，请先启动并确认就绪。"
    # Execute in the exact container checked above, even during a rolling restart.
    if [ -t 0 ]; then exec docker exec -it "$container" /stone "$@"; fi
    exec docker exec -i "$container" /stone "$@" ;;
  migrate)
    if [ "$MODE" = development ]; then
      compose build --quiet server
      storage_up
    fi
    migrate_and_sync ;;
  sync-catalog)
    if [ "$MODE" = development ]; then compose build --quiet server; fi
    sync_catalog ;;
  status)
    compose ps
    compose run --rm --no-deps -T server status ;;
  cleanup)
    compose run --rm --no-deps -T server cleanup ;;
  recover)
    if [ -t 0 ]; then tty_opt=-i; else tty_opt=-T; fi
    compose run "$tty_opt" --rm --no-deps -e CONFIRM_ENV -e ADMIN_ID -e CONFIRM_ID -e REASON server recover-admin ;;
esac
