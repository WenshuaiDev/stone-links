# Shared Compose operations. Callers select PROJECT, OVERLAY and MODE explicitly.
compose() {
  case "$MODE" in
    production) set -- --env-file "${DEPLOY_FILE:?}" "$@" ;;
    development) set -- --progress quiet --env-file /dev/null "$@" ;;
    verify) set -- --env-file /dev/null "$@" ;;
    *) return 2 ;;
  esac
  docker compose -p "$PROJECT" -f compose.yaml -f "$OVERLAY" "$@"
}

development_project() {
  if [ -n "${DEPLOY_FILE+x}${DEPLOY_PROJECT+x}" ]; then
    fail '开发命令仅操作本地环境，请在未设置 DEPLOY_FILE 和 DEPLOY_PROJECT 的终端运行。'
  fi
  MODE=development
  OVERLAY=deploy/compose/dev.yaml
  PROJECT=${DEV_PROJECT:-stone-links}
  export WEB_PORT=${WEB_PORT:-5173} STONE_DB=stone
  unset COMPOSE_FILE COMPOSE_PROFILES COMPOSE_PROJECT_NAME
}

# Compose down preserves named volumes. Look up their actual names, including
# volumes created outside Compose, before opening or provisioning any of them.
check_project_volumes() (
  expected_mode=$1
  volumes=$(docker volume ls --filter "name=^${PROJECT}_" --format \
    '{{.Name}}|{{.Label "com.docker.compose.project"}}|{{.Label "com.docker.compose.volume"}}|{{.Label "io.stone-links.mode"}}' </dev/null)
  while IFS='|' read -r name owner key mode; do
    case "$name" in "${PROJECT}_"*) ;; *) continue ;; esac
    role=${name#"${PROJECT}_"}
    case "$role" in
      pgdata|database-secrets|app-secrets|owner-secrets|catalog-secrets|tls|fixtures) ;;
      *) continue ;;
    esac
    if [ "$owner" != "$PROJECT" ] || [ "$key" != "$role" ] || [ "$mode" != "$expected_mode" ]; then
      echo "数据卷 $name 归属不明或与当前配置不符。已保留原卷，请核对部署项目或更换 DEV_PROJECT。" >&2
      exit 1
    fi
  done <<VOLUMES
$volumes
VOLUMES
)

# Compose finds containers by project even if different files were supplied.
# Check the stack before migration, including when only the database is up.
check_project() {
  configs=$(docker ps -a --filter "label=com.docker.compose.project=$PROJECT" \
    --format '{{.Label "com.docker.compose.project.config_files"}}' </dev/null)
  volume_mode=$MODE
  # Deployment rehearsals use the running, isolated test stack and its CLI.
  if [ "$MODE" = production ] && [ "$DEPLOY_FILE" = /dev/null ] &&
     [ "${STONE_ENV:-}" = verify ] && [ "${STONE_DB:-}" = stone_test ] &&
     printf '%s\n' "$configs" | grep -F '/deploy/compose/test.yaml' >/dev/null; then
    volume_mode=verify
  fi
  check_project_volumes "$volume_mode"
  [ -n "$configs" ] || return 0
  case "$MODE" in
    development)
      if printf '%s\n' "$configs" | grep -Fv "/$OVERLAY" >/dev/null; then
        fail "项目 $PROJECT 与开发配置不符，请核对 DEV_PROJECT。"
      fi ;;
    production)
      if printf '%s\n' "$configs" | grep -F '/deploy/compose/dev.yaml' >/dev/null; then
        fail "项目 $PROJECT 与部署配置不符，请核对 DEPLOY_PROJECT。"
      fi ;;
  esac
}

init_volumes() {
  case "$MODE" in
    development) set -- ;;
    verify)
      assert_fresh
      set -- -v "${PROJECT}_tls:/tls" -v "${PROJECT}_fixtures:/fixture" ;;
    *) return 1 ;;
  esac
  for vol in pgdata database-secrets app-secrets owner-secrets catalog-secrets $(if [ "$MODE" = verify ]; then echo tls fixtures; fi); do
    docker volume create --label "io.stone-links.mode=$MODE" \
      --label "com.docker.compose.project=$PROJECT" --label "com.docker.compose.volume=$vol" "${PROJECT}_$vol" >/dev/null
  done
  # Another Compose project may have claimed a name during the image build.
  check_project_volumes "$MODE"
  docker run --rm --network none -v "$PWD/tools/lib/provision.sh:/provision.sh:ro" "$@" \
    -v "${PROJECT}_database-secrets:/db" -v "${PROJECT}_app-secrets:/app" -v "${PROJECT}_owner-secrets:/owner" -v "${PROJECT}_catalog-secrets:/catalog" \
    golang:1.25.5-bookworm sh /provision.sh "$MODE"
}

# DDL and catalog synchronization use separate, short-lived credentials.
migrate() {
  compose run -T --rm --no-deps migrate
}

sync_catalog() {
  compose run -T --rm --no-deps -e "RETIRE_MODULES=${RETIRE_MODULES:-}" -e "RETIRE_ROLES=${RETIRE_ROLES:-}" catalog
}

migrate_and_sync() {
  migrate
  sync_catalog
}

storage_up() {
  init_volumes
  compose up -d --wait --wait-timeout 90 postgres redis
  if [ "$MODE" = verify ]; then
    for component in postgres redis; do
      container=$(compose ps -q "$component")
      test "$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$container")" = "$PROJECT" || return 1
      test "$(docker inspect -f '{{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}' "$container")" = "${PROJECT}_data" || return 1
    done
    test "$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/var/lib/postgresql/data"}}{{.Name}}{{end}}{{end}}' "$(compose ps -q postgres)")" = "${PROJECT}_pgdata" || return 1
    test "$(sql -c 'select current_database()')" = stone_test || return 1
    test "$(compose exec -T redis redis-cli dbsize)" = 0 || return 1
  fi
}

database_up() {
  storage_up
  migrate_and_sync
}

ready() {
  attempt=0
  until compose exec -T postgres wget -q -O - -T 3 http://server:8080/readyz 2>/dev/null | grep -qx ready; do
    attempt=$((attempt+1))
    if [ "$attempt" -ge 30 ]; then compose logs --tail=8 server; return 1; fi
    sleep 1
  done
}

sql() {
  compose exec -T postgres psql -XqAt -U postgres -d "$STONE_DB" -v ON_ERROR_STOP=1 "$@"
}
