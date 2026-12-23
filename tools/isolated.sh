#!/bin/sh
set -eu
test "$STONE_DB" = stone_test && test "$STONE_ENV" = verify || exit 2
MODE=verify
OVERLAY=deploy/check.yaml
PROJECT="slcheck-$(date +%s)-$$-$1"
export INTEGRATION_INSTANCE="$PROJECT"
EVIDENCE_DIR="$EVIDENCE_DIR/$1"
mkdir -p "$EVIDENCE_DIR"
. ./tools/stack.sh
cleanup_test_stack(){
  code=$?
  trap - EXIT
  compose --profile tests --profile maintenance down -v --remove-orphans || code=1
  exit "$code"
}
assert_fresh
trap cleanup_test_stack EXIT
trap 'exit 2' HUP INT TERM
echo "isolated project=$PROJECT stage=$1"
database_up
case "$1" in
  integration)
    sql -c "CREATE SCHEMA verification; CREATE TABLE verification.instance(id int PRIMARY KEY CHECK(id=1),instance text NOT NULL); INSERT INTO verification.instance VALUES(1,'$PROJECT')"
    compose exec -T redis redis-cli SET verification:instance "$PROJECT" EX 1800 | grep -qx OK
    compose run --no-deps -T --rm integration > "$EVIDENCE_DIR/go.log" 2>&1 || { tail -50 "$EVIDENCE_DIR/go.log";exit 1; }
    grep -q '^--- PASS: TestX' "$EVIDENCE_DIR/go.log"
    if grep -q '^--- SKIP:' "$EVIDENCE_DIR/go.log";then exit 1;fi
    grep -E '^--- PASS:|^ok[[:space:]]' "$EVIDENCE_DIR/go.log"
    exit 0 ;;
  operations) . ./tools/operations.sh ;;
  *)
    if [ "$1" = release ]; then
      migrate_and_sync
      test "$(sql -c "select count(*) from users")" = 0
      test "$(sql -c "select count(*) from grants")" = 0
      test "$(sql -c "select count(*) from pg_tables where schemaname='public' and tablename not in ('identity_guard','users','audit_logs','password_tokens','goose_db_version','roles','permissions','role_permissions','permission_dependencies','scope_versions','grants','grant_scope_groups','grant_scope_conditions','authorization_state')")" = 0
      sql -c "select revision,catalog_digest from authorization_state" > "$EVIDENCE_DIR/catalog.txt"
      sql -c "select version_id,is_applied from goose_db_version order by id" > "$EVIDENCE_DIR/migration.txt"
    fi
    compose up -d --no-build server web
    ready
    if [ "$1" = release ]; then
      # Use the deployment launcher against this already running isolated project.
      if DEV_PROJECT="$PROJECT" ./stone create admin </dev/null >"$EVIDENCE_DIR/wrong-project.log" 2>&1; then exit 1; fi
      grep -q '配置不符' "$EVIDENCE_DIR/wrong-project.log"
      if SITE_ORIGIN=https://other.invalid DEPLOY_FILE=/dev/null DEPLOY_PROJECT="$PROJECT" ./stone create admin </dev/null >"$EVIDENCE_DIR/wrong-site.log" 2>&1; then exit 1; fi
      grep -q '配置不符' "$EVIDENCE_DIR/wrong-site.log"
      bootstrap_password | DEPLOY_FILE=/dev/null DEPLOY_PROJECT="$PROJECT" ./stone create admin --username ops.release --name 发布验收
    else
      bootstrap_fixture
    fi
    case "$1" in
      release) harness node /checks/release.mjs ;;
      contract) harness pnpm run test:contract ;;
      security) harness node /checks/security.mjs ;;
      boundaries) harness node /checks/boundaries.mjs ;;
      chromium|webkit|rbac-chromium|rbac-webkit|layout-chromium|layout-webkit)
        engine=${1##*-}
        browser_suite(){
          compose run --rm --no-deps -T -v "$EVIDENCE_DIR:/evidence" browser pnpm run test:e2e "--project=$engine" "$@"
        }
        case "$1" in
          layout-*)
            browser_suite responsive.spec.ts
            test "$(wc -l < "$EVIDENCE_DIR/layout.ndjson")" -ge 96
            grep -q '"title":"布局 · 窄屏导航' "$EVIDENCE_DIR/browser-results.ndjson"
            grep -q '"title":"布局 · 第 2 页' "$EVIDENCE_DIR/browser-results.ndjson" ;;
          rbac-*)
            browser_suite rbac.spec.ts
            grep -q '"title":"RBAC ' "$EVIDENCE_DIR/browser-results.ndjson" ;;
          *)
            browser_suite --grep-invert '(rbac|responsive)\.spec\.ts'
            grep -q '"title":"F03' "$EVIDENCE_DIR/browser-results.ndjson"
            test "$(wc -l < "$EVIDENCE_DIR/browser-results.ndjson")" -ge 8
            grep -q '"title":"W08 ' "$EVIDENCE_DIR/browser-results.ndjson" ;;
        esac
        test -s "$EVIDENCE_DIR/browser-results.ndjson"
        if grep -qv '"status":"passed"' "$EVIDENCE_DIR/browser-results.ndjson";then exit 1;fi
        before=$(sql -c "select count(*)||':'||(select count(*) from users)||':'||(select count(*) from roles)||':'||(select count(*) from grants)||':'||(select revision from authorization_state) from audit_logs")
        compose restart server
        ready
        test "$(sql -c "select count(*)||':'||(select count(*) from users)||':'||(select count(*) from roles)||':'||(select count(*) from grants)||':'||(select revision from authorization_state) from audit_logs")" = "$before"
        echo "F03 after restart audits:users:roles:grants:revision=$before" ;;
      rbac) harness node /checks/rbac.mjs ;;
      performance|authorization)
        docker info --format 'cpu={{.NCPU}} memory={{.MemTotal}}'
        docker ps --format '{{.Image}} {{.Status}}'
        compose exec -T redis redis-cli info stats | grep expired_keys
        harness node /checks/performance.mjs "$1"
        compose exec -T redis redis-cli info stats | grep expired_keys
        # Unique offline fixture only. Never enumerate the application cache.
        compose exec -T redis sh -ec 'redis-cli --scan --pattern "admin:verify:identity:v1:*" | while read -r key; do
          test "$(redis-cli pttl "$key")" != -1 || exit 1
        done'
        echo 'F04 resources and TTL verified' ;;
      *) exit 2 ;;
    esac ;;
esac
sql -F '|' -c "select request_id, client_request_id, action, result, reason, occurred_at, change_summary->>'versionBefore', change_summary->>'versionAfter',actor_id,target_id from audit_logs order by occurred_at" > "$EVIDENCE_DIR/audit.txt"
compose logs --no-color server web > "$EVIDENCE_DIR/service.log"
if grep -qiE 'argon2id|set-cookie:|__Host-admin|csrfToken|session:|@example|authorization:|BEGIN .*PRIVATE KEY|/users\?' "$EVIDENCE_DIR"/*service.log;then
  rm "$EVIDENCE_DIR"/*service.log
  echo "unsafe application logs";exit 1
fi
echo "S08 $1 service and proxy log checks passed"
