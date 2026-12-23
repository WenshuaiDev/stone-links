# Use disposable resources only. Importing this file does not start a service.
. ./tools/lib/compose.sh

assert_fresh_dev() {
  case "$1" in slcheck-[0-9]*-[0-9]*-*) ;; *) echo 'unsafe test project'; return 1 ;; esac
  containers=$(docker ps -aq --filter "label=com.docker.compose.project=$1") || return 1
  volumes=$(docker volume ls -q --filter "name=^${1}_") || return 1
  networks=$(docker network ls -q --filter "name=^${1}_") || return 1
  test -z "$containers$volumes$networks"
}

assert_fresh() {
  test "$STONE_ENV" = verify && test "$STONE_DB" = stone_test || return 1
  assert_fresh_dev "$PROJECT"
}

dc_dev() (
  MODE=development
  PROJECT=$1
  shift
  OVERLAY=deploy/compose/dev.yaml
  compose "$@"
)

drop_dev() {
  case "$1" in slcheck-[0-9]*-[0-9]*-*) ;; *) return 2 ;; esac
  dc_dev "$1" --profile maintenance down -v --remove-orphans
}

finish_test_environment() {
  result=$?
  trap - EXIT
  if [ -n "${monitor:-}" ]; then
    touch "$EVIDENCE_DIR/finished"
    wait "$monitor" || :
  fi
  compose --profile tests --profile maintenance down -v --remove-orphans >"$EVIDENCE_DIR/cleanup.log" 2>&1 || result=1
  exit "$result"
}

start_test_environment() {
  MODE=verify
  OVERLAY=deploy/compose/test.yaml
  PROJECT="slcheck-$(date +%s)-$$-$1"
  export INTEGRATION_INSTANCE="$PROJECT"
  assert_fresh
  trap finish_test_environment EXIT
  trap 'exit 2' HUP INT TERM
  echo "isolated project=$PROJECT stage=$1"
}

# Harness and browser see only the disposable credentials created for this run.
bootstrap_password(){
  docker run --rm --network none -v "${PROJECT}_fixtures:/fixture:ro" golang:1.25.5-bookworm cat /fixture/admin
}
bootstrap_fixture(){
  bootstrap_password | compose exec -T server /stone create admin --username "${1:-admin}" --name 验收管理员
}
harness(){
  compose run --rm -T --no-deps -v "$EVIDENCE_DIR:/evidence" harness "$@"
}

check_service_logs() {
  compose logs --no-color server web >"$EVIDENCE_DIR/service.log"
  if grep -iqE 'argon2id|set-cookie:|__Host-admin|csrfToken|session:|@example|authorization:|BEGIN .*PRIVATE KEY|/users\?|contentBase64|previewToken|/device/v1/.*[?]' "$EVIDENCE_DIR"/*service.log; then
    rm "$EVIDENCE_DIR"/*service.log
    echo "unsafe logs"
    exit 1
  fi
}
