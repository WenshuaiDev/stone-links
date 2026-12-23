#!/bin/sh
set -eu
base_tag=${STONE_TAG:?}
root=${EVIDENCE_DIR:?}
mkdir "$root"
d=server/tests/fixtures
. ./tools/test/environment.sh
. ./tests/architecture/extensions/build.sh
MODE=verify
OVERLAY=deploy/compose/test.yaml
prefix="slcheck-$(date +%s)-$$"
prepare(){
  PROJECT="$prefix-$1"
  export STONE_TAG=$base_tag
  database_up
  compose up -d --no-build server
  ready
  bootstrap_fixture
  compose stop server
  prepare_providers
}
inventory() {
  docker run --rm --user "$(id -u):$(id -g)" --network none -v "$PWD:/tree:ro" -v "$root:/out" \
    python:3.13-alpine python -B /tree/tools/check/inputs.py "$1"
}
cleanup(){
  status=$?
  trap - EXIT
  for set in main other; do
    PROJECT="$prefix-$set"
    compose --profile tests --profile maintenance down -v --remove-orphans >>"$root/cleanup.log" 2>&1 || {
      tail -10 "$root/cleanup.log"
      status=1
    }
  done
  exit "$status"
}
for set in main other;do PROJECT="$prefix-$set";assert_fresh;done
trap cleanup EXIT
trap 'exit 2' HUP INT TERM
inventory snapshot
for name in a b; do
  GEN_FIXTURE=$name sh tools/build/generate.sh check-generated
done
prepare main
prepare other
stage(){
  phase=$1
  selection=$2
  PROJECT="$prefix-$3"
  EVIDENCE_DIR="$root/$phase"
  mkdir -p "$EVIDENCE_DIR"
  work="$EVIDENCE_DIR/input"
  mkdir "$work"
  stage_inputs "$work" "$selection"
  docker run --rm -v "$work:/workspace:ro" -v stoneauth-buf:/root/.cache/buf "stone-gen:$base_tag" sh -ec 'buf build -o /tmp/base.binpb;sha256sum /tmp/base.binpb' > "$EVIDENCE_DIR/descriptor.txt"
  sql -c "select revision,catalog_digest from authorization_state" > "$EVIDENCE_DIR/before.txt"
  compose stop server web
  retire=""
  case "$phase" in
    F4) retire=sample_a ;;
    F5) retire=sample_b ;;
  esac
  if [ "$selection" = product ];then
    export STONE_TAG=$base_tag
    (RETIRE_MODULES="$retire"; sync_catalog)
    if [ "$phase" = F5 ];then
      sql -c "drop schema if exists sample_a cascade; drop schema if exists sample_b cascade; drop schema if exists fixture_apps cascade"
    fi
  else
    sql < "$d/assembly/migration.sql"
    for module in a b;do
      if [ -d "$work/$d/$module" ];then sql < "$work/$d/$module/migration.sql";fi
    done
    export STONE_TAG="$base_tag-$selection"
    if ! docker image inspect "stone-links-server:$STONE_TAG" >/dev/null 2>&1 || [ ! -f "$root/$selection.built" ];then
      build_fixtures "$work" "$selection"
      touch "$root/$selection.built"
    fi
    if [ "$phase" = F4 ];then
      if compose run -T --rm --no-deps catalog;then echo "unconfirmed module removal accepted";exit 1;fi
      sql -c "select revision,catalog_digest from authorization_state" > "$EVIDENCE_DIR/refused.txt"
      cmp "$EVIDENCE_DIR/before.txt" "$EVIDENCE_DIR/refused.txt"
    fi
    (RETIRE_MODULES="$retire"; sync_catalog)
    if [ "$phase" = F4 ];then
      sql -c "drop schema sample_a cascade;insert into fixture_apps.steps(name) values('retirement-installed')"
      wait "$retiring" || { cat "$root/F3/retirement.log";exit 1; }
    fi
  fi
  compose up -d --no-build --force-recreate server web
  ready
  harness node /checks/architecture/extensions/extensions.mjs "$phase" "$selection"
  if [ "$phase" = F1 ] || [ "$phase" = F2 ];then
    bootstrap_password |
       compose run -T --rm --no-deps server check-delivery >"$EVIDENCE_DIR/worker.log" 2>&1 &
    worker=$!
    harness node /checks/architecture/extensions/tasks.mjs "$selection" || { cat "$EVIDENCE_DIR/worker.log";exit 1; }
    wait "$worker" || { cat "$EVIDENCE_DIR/worker.log";exit 1; }
  fi
  if [ "$phase" = reinstall ];then
    harness node /checks/architecture/extensions/scale.mjs
  fi
  case "$phase" in
  F1|F2|F3|F4)
    compose run --rm --no-deps -T -e EXTENSION_PHASE="$phase" -v "$EVIDENCE_DIR:/evidence" browser pnpm exec playwright test --config=tests/fixtures/playwright.fixtures.config.ts
    test "$(grep -c '"status":"passed"' "$EVIDENCE_DIR/browser-results.ndjson")" = 2 ;;
  esac
  sql -F '|' -c "select request_id, client_request_id, action, result, reason, occurred_at,actor_id,target_id from audit_logs order by occurred_at" > "$EVIDENCE_DIR/audit.txt"
  sql -c "select revision,catalog_digest from authorization_state" > "$EVIDENCE_DIR/after.txt"
  compose exec -T postgres pg_dump -U postgres --schema-only --schema=public --no-privileges --no-owner stone_test | sed '/^\\restrict/d;/^\\unrestrict/d;/^--/d' > "$EVIDENCE_DIR/schema.sql"
  grep -q 'CREATE TABLE public.roles' "$EVIDENCE_DIR/schema.sql"
  grep -q 'CREATE TABLE public.devices' "$EVIDENCE_DIR/schema.sql"
  if [ "$phase" != F0 ];then
    cmp "$root/F0/schema.sql" "$EVIDENCE_DIR/schema.sql"
    cmp "$root/F0/descriptor.txt" "$EVIDENCE_DIR/descriptor.txt"
  fi
  inventory check
  rm -rf "$work"
  echo "$phase $selection live probes, schema, descriptor and immutable inputs checked"
}
stage F0 product main
stage F1 a main
stage F2 b other
stage F3 both main
bootstrap_password |
 compose run -T --rm --no-deps server check-delivery > "$root/F3/retirement.log" 2>&1 &
retiring=$!
n=0
until [ "$(sql -c "select count(*) from fixture_apps.steps where name='retirement-armed'")" = 1 ];do
  n=$((n+1))
  if [ "$n" -gt 50 ] || ! kill -0 "$retiring" 2>/dev/null;then cat "$root/F3/retirement.log";exit 1;fi
  sleep 0.25
done
stage F4 b main
# Keep the F4 branch unchanged for F5. No data dump leaves the test container.
compose stop server web
compose exec -T postgres pg_dump -U postgres -Fc -f /dev/shm/f4.dump stone_test
stage reinstall both main
compose stop server web
sql -c "DROP SCHEMA sample_a CASCADE"
compose exec -T postgres sh -ec 'pg_restore --exit-on-error -U postgres -d stone_test --clean --if-exists /dev/shm/f4.dump && rm /dev/shm/f4.dump'
sql -c "select revision,catalog_digest from authorization_state" > "$root/reinstall/restored.txt"
cmp "$root/F4/after.txt" "$root/reinstall/restored.txt"
stage F5 product main
echo "PASS F0-F5 extended product, reinstallation, tasks and filters"
