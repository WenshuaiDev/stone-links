#!/bin/sh
# Production is always an explicit choice. No bootstrap on startup.
set -eu
test -r "$DEPLOY_FILE"
: "${DEPLOY_PROJECT:?Supply the exact production Compose project}"
deploy(){
 docker compose --env-file "$DEPLOY_FILE" -p "$DEPLOY_PROJECT" -f compose.yaml -f deploy/publish.yaml "$@"
}
case "$1" in
  migrate)
    deploy run -T --rm --no-deps migrate
    deploy run -T --rm --no-deps -e "RETIRE_MODULES=${RETIRE_MODULES:-}" -e "RETIRE_ROLES=${RETIRE_ROLES:-}" catalog ;;
  sync-catalog) deploy run -T --rm --no-deps -e "RETIRE_MODULES=${RETIRE_MODULES:-}" -e "RETIRE_ROLES=${RETIRE_ROLES:-}" catalog ;;
  status) deploy ps; deploy run -T --rm --no-deps server status ;;
  cleanup) deploy run -T --rm --no-deps server "$1" ;;
  recover-admin)
    if [ -t 0 ]; then tty_opt=-i; else tty_opt=-T; fi
    deploy run "$tty_opt" --rm --no-deps -e CONFIRM_ENV -e ADMIN_ID -e CONFIRM_ID -e REASON server "$1" ;;
  *) echo 'production lifecycle uses explicit docker compose commands' >&2; exit 2 ;;
esac
