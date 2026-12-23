#!/bin/sh
# Sourced by development and test drivers. No secrets cross the host shell.
compose() {
  docker compose --env-file /dev/null -p "$PROJECT" -f compose.yaml -f "$OVERLAY" "$@"
}
assert_fresh(){
  case "$PROJECT" in slcheck-[0-9]*-[0-9]*-*) ;; *) echo "unsafe verification project";return 1;; esac
  test "$STONE_ENV" = verify && test "$STONE_DB" = stone_test || return 1
  for vol in pgdata database-secrets app-secrets owner-secrets catalog-secrets tls fixtures; do
    if docker volume inspect "${PROJECT}_$vol" >/dev/null 2>&1;then echo "refusing existing $vol";return 1;fi
  done
  for net in front data; do
    if docker network inspect "${PROJECT}_$net" >/dev/null 2>&1;then echo "refusing existing $net";return 1;fi
  done
}
init_volumes(){
  case "$MODE" in
    development) set -- ;;
    verify)
      assert_fresh
      set -- -v "${PROJECT}_tls:/tls" -v "${PROJECT}_fixtures:/fixture" ;;
    *) return 1 ;;
  esac
  for vol in database-secrets app-secrets owner-secrets catalog-secrets $(if [ "$MODE" = verify ]; then echo tls fixtures; fi); do
    docker volume create --label "com.docker.compose.project=$PROJECT" --label "com.docker.compose.volume=$vol" "${PROJECT}_$vol" >/dev/null
  done
  docker run --rm --network none -v "$PWD/tools:/checks:ro" "$@" \
    -v "${PROJECT}_database-secrets:/db" -v "${PROJECT}_app-secrets:/app" -v "${PROJECT}_owner-secrets:/owner" -v "${PROJECT}_catalog-secrets:/catalog" \
    golang:1.25.5-bookworm sh /checks/provision.sh "$MODE"
}
# Each job uses its own credentials. A failed sync stops deployment before serve.
migrate_and_sync(){
  compose run -T --rm --no-deps migrate
  compose run -T --rm --no-deps -e "RETIRE_MODULES=${RETIRE_MODULES:-}" -e "RETIRE_ROLES=${RETIRE_ROLES:-}" catalog
}
database_up(){
  init_volumes
  compose up -d --wait --wait-timeout 90 postgres redis
  if [ "$MODE" = verify ];then
    for component in postgres redis; do
      container=$(compose ps -q "$component")
      test "$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "$container")" = "$PROJECT" || return 1
      test "$(docker inspect -f '{{index .Config.Labels "com.docker.compose.service"}}' "$container")" = "$component" || return 1
      test "$(docker inspect -f '{{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}' "$container")" = "${PROJECT}_data" || return 1
    done
    test "$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/var/lib/postgresql/data"}}{{.Name}}{{end}}{{end}}' "$(compose ps -q postgres)")" = "${PROJECT}_pgdata" || return 1
    test "$(sql -c 'select current_database()')" = stone_test || return 1
    test "$(compose exec -T redis redis-cli dbsize)" = 0 || return 1
  fi
  migrate_and_sync
}
ready(){
  i=0
  until compose exec -T postgres wget -q -O - -T 3 http://server:8080/readyz 2>/dev/null | grep -qx ready; do
     i=$((i+1))
     if [ "$i" -ge 30 ]; then compose logs --tail=8 server; return 1; fi
     sleep 1
  done
}
bootstrap_password(){
  docker run --rm --network none -v "${PROJECT}_fixtures:/fixture:ro" golang:1.25.5-bookworm cat /fixture/admin
}
bootstrap_fixture(){
  bootstrap_password | compose exec -T server /stone create admin --username "${1:-admin}" --name 验收管理员
}
sql(){
  compose exec -T postgres psql -XqAt -U postgres -d "$STONE_DB" -v ON_ERROR_STOP=1 "$@"
}
harness(){
  compose run --rm -T --no-deps -v "$EVIDENCE_DIR:/evidence" harness "$@"
}
