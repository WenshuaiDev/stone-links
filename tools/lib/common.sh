# Shared by host-side scripts. Keep loading this file free of side effects.
step() {
  printf '\n[%s] %s\n' "$(date +%H:%M:%S)" "$*"
}

fail() {
  printf '\n失败  %s\n' "$*" >&2
  exit 1
}

# Invoke before choosing build inputs or creating disposable databases. In
# particular a developer's port and deployment credentials must not leak in.
check_environment() {
  unset RETIRE_MODULES RETIRE_ROLES COMPOSE_FILE COMPOSE_PROFILES COMPOSE_PROJECT_NAME
  unset WEB_PORT DEV_PROJECT LOCAL_HTTP LOG_LEVEL TRUSTED_PROXY DEPLOY_FILE DEPLOY_PROJECT
  unset VITE_SITE_NAME VITE_SITE_TITLE VITE_SITE_ICON VITE_SITE_BACKGROUND VITE_SITE_PRIMARY
  unset SITE_ID COOKIE_NAME SESSION_IDLE SESSION_ABSOLUTE TOKEN_TTL HASH_CONCURRENCY
  unset HASH_WAIT IP_WINDOW IP_LIMIT FAILURE_WINDOW FAILURE_LIMIT DB_POOL REDIS_POOL
  unset REDIS_TIMEOUT DB_LOCK_TIMEOUT API_TIMEOUT CONFIRM_ENV ADMIN_ID CONFIRM_ID REASON
  export STONE_ENV=verify STONE_DB=stone_test SITE_ORIGIN=https://web
  export STONE_TAG=${STONE_TAG:-verify-$(date +%s)-$$}
  export GO_MOD_VOLUME=${GO_MOD_VOLUME:-stoneauth-go-mod}
  export GO_BUILD_VOLUME=${GO_BUILD_VOLUME:-stoneauth-go-build}
}

# Create one private evidence root per run, never append to a previous run.
prepare_evidence() {
  umask 077
  if [ -n "${EVIDENCE_DIR:-}" ]; then
    case "$EVIDENCE_DIR" in /*) ;; *) fail 'EVIDENCE_DIR 请使用新的绝对路径' ;; esac
    mkdir -p "$(dirname "$EVIDENCE_DIR")"
    mkdir "$EVIDENCE_DIR" || fail "请为本次验收选择未使用的目录 $EVIDENCE_DIR"
  else
    base=${TMPDIR:-/tmp}
    if [ -d "$HOME/Work/Runtime/scratch" ]; then base=$HOME/Work/Runtime/scratch; fi
    EVIDENCE_DIR=$(mktemp -d "$base/$(date +%F)-stone-check.XXXXXXXX")
    if [ "$1" != verify ]; then
      trap 'rm -rf "$EVIDENCE_DIR"' EXIT
    fi
  fi
  export EVIDENCE_DIR
  printf '运行记录  %s\n' "$EVIDENCE_DIR"
}
