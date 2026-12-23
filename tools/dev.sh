#!/bin/sh
set -eu
if [ -n "${DEPLOY_FILE:-}" ];then exec sh tools/maintenance.sh "$@";fi
PROJECT=${DEV_PROJECT:-stone-links}
MODE=development
OVERLAY=deploy/dev.yaml
export WEB_PORT=${WEB_PORT:-5173}
. ./tools/stack.sh
case "$1" in
  dev)
    compose build server web
    database_up
    compose up -d --no-build server web
    ready
    compose run --no-deps -T --rm server status
    i=0
    until compose exec -T web node -e 'fetch("http://127.0.0.1:5173/readyz").then(r=>process.exit(r.ok?0:1)).catch(()=>process.exit(1))'; do
       i=$((i+1)); [ "$i" -lt 25 ] || exit 1
       sleep 1
    done
    printf 'ready  http://127.0.0.1:%s\n' "$WEB_PORT" ;;
  down) compose down ;;
  migrate) compose build server; database_up ;;
  recover-admin)
    if [ -t 0 ]; then set -- "$1" -i; else set -- "$1" -T; fi
    compose run "$2" --rm --no-deps -e CONFIRM_ENV -e ADMIN_ID -e CONFIRM_ID -e REASON server "$1" ;;
  sync-catalog)
    compose build server
    compose run -T --rm --no-deps -e "RETIRE_MODULES=${RETIRE_MODULES:-}" -e "RETIRE_ROLES=${RETIRE_ROLES:-}" catalog ;;
  status) compose ps; compose run --rm --no-deps -T server status ;;
  cleanup) compose run --rm --no-deps -T server "$1" ;;
  *) exit 2 ;;
esac
