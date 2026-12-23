# Shared by the device checks and browser runs. Only disposable projects.
set -eu
unset COMPOSE_FILE COMPOSE_PROFILES COMPOSE_PROJECT_NAME LOCAL_HTTP DEPLOY_FILE RETIRE_MODULES RETIRE_ROLES
unset COOKIE_NAME SITE_ID TRUSTED_PROXY API_TIMEOUT LOG_LEVEL
export STONE_TAG=${STONE_TAG:?set an isolated tag}
export STONE_ENV=verify STONE_DB=stone_test SITE_ORIGIN=https://web
export STONE_ENTRY=device IP_LIMIT=2000 FAILURE_LIMIT=200
export SESSION_IDLE=30m SESSION_ABSOLUTE=8h
export GO_MOD_VOLUME=${GO_MOD_VOLUME:-stoneauth-go-mod} GO_BUILD_VOLUME=${GO_BUILD_VOLUME:-stoneauth-go-build}
case "$EVIDENCE_DIR" in /*) ;; *) echo "expected absolute evidence path";exit 2;; esac
mkdir -p "$EVIDENCE_DIR"
MODE=verify
OVERLAY=deploy/check.yaml
PROJECT="slcheck-$(date +%s)-$$-device"
. ./tools/stack.sh
assert_fresh
finish(){
 status=$?
 trap - EXIT
 if [ -n "${monitor:-}" ];then touch "$EVIDENCE_DIR/finished";wait "$monitor" || :;fi
 compose --profile tests --profile maintenance down -v --remove-orphans >"$EVIDENCE_DIR/cleanup.log" 2>&1 || status=1
 exit "$status"
}
trap finish EXIT
trap 'exit 2' HUP INT TERM
build_device(){
 docker build -q --build-arg STONE_ENTRY=device --build-arg "STONE_VERSION=$STONE_TAG" -t "stone-links-server:$STONE_TAG" -f deploy/server.Dockerfile .
 docker build -q --target tools -t "stone-links-tools:$STONE_TAG" -f deploy/web.Dockerfile .
 docker build -q --build-arg STONE_ENTRY=device -t "stone-links-web:$STONE_TAG" -f deploy/web.Dockerfile .
 docker build -q -t "stone-links-browser:$STONE_TAG" -f deploy/browser.Dockerfile .
}
inventory(){
 sql -c "select revision,catalog_digest,(select count(*) from audit_logs),(select count(*) from grants),
 (select count(*) from permissions),(select count(*) from scope_versions),(select revision from device_scope_state)
 from authorization_state;select version_id from device_db_version order by version_id"
}
business_snapshot(){
 sql -c "SELECT 'devices',status,count(*),sum(version),sum(membership_version)
          FROM devices WHERE deleted_at IS NULL GROUP BY status ORDER BY status;
 SELECT 'deleted',count(*) FROM devices WHERE deleted_at IS NOT NULL;
 SELECT 'groups',count(*),coalesce(sum(version),0),coalesce(sum(member_revision),0) FROM device_groups WHERE deleted_at IS NULL;
 SELECT 'members',count(*) FROM device_group_members;
 SELECT 'events',count(*) FROM device_events;
 SELECT 'operations',count(*) FROM device_operations;
 SELECT 'batches',count(*) FROM device_batches;
 SELECT 'items',result,count(*) FROM device_batch_items GROUP BY result ORDER BY result;
 SELECT 'exports',status,count(*),sum(row_count) FROM device_export_jobs GROUP BY status ORDER BY status;
 SELECT 'audit',category,result,count(*) FROM audit_logs WHERE source='MODULE' GROUP BY category,result ORDER BY category,result;
 SELECT 'scope',revision FROM device_scope_state;"
}
device_up(){
 database_up
 inventory > "$EVIDENCE_DIR/initial.txt"
 business_snapshot >"$EVIDENCE_DIR/data-before.txt"
 for i in 1 2;do migrate_and_sync;inventory >"$EVIDENCE_DIR/repeated-$i.txt";cmp "$EVIDENCE_DIR/initial.txt" "$EVIDENCE_DIR/repeated-$i.txt";done
 sql -c "select code,definition_version,scope_domain,risk_level from permissions where module='device' and status='ACTIVE' order by code" >"$EVIDENCE_DIR/catalog.txt"
 test "$(wc -l < "$EVIDENCE_DIR/catalog.txt")" -eq 15
 compose up -d --no-build server web
 ready
 bootstrap_fixture
 docker run --rm --network none -v "${PROJECT}_fixtures:/fixture" -v "$PWD/tools/device:/tools:ro" python:3.13-alpine python -B /tools/xlsx.py create
}
device_browser(){
 engine=$1
 shift
 compose run --rm --no-deps -T -v "$EVIDENCE_DIR:/evidence" -e "STONE_LOAD=${STONE_LOAD:-idle}" browser pnpm exec playwright test -c tests/device/playwright.config.ts "--project=$engine" "$@"
}
logs(){
 business_snapshot >"$EVIDENCE_DIR/data-after.txt"
 sql -c "select request_id,client_request_id,operation_id,batch_id,item_id,target_id,action,category,result,reason,version_before,version_after from audit_logs where source='MODULE' order by occurred_at" >"$EVIDENCE_DIR/audit.txt"
 sql -c "select device_id,event_type,version,membership_version,batch_id,item_id,operation_id,request_id from device_events order by occurred_at" >"$EVIDENCE_DIR/history.txt"
 compose logs --no-color server web >"$EVIDENCE_DIR/service.log"
 if grep -iqE 'argon2id|set-cookie:|__Host-admin|csrfToken|session:|@example|authorization:|BEGIN .*PRIVATE KEY|contentBase64|previewToken|/device/v1/.*[?]' "$EVIDENCE_DIR/service.log";then
  rm "$EVIDENCE_DIR/service.log"
  echo "unsafe logs";exit 1
 fi
}
