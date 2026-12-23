# Device-specific fixtures and assertions; isolation is managed by the shared driver.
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
 test "$(wc -l < "$EVIDENCE_DIR/catalog.txt")" -eq 41
 compose up -d --no-build server web
 ready
 bootstrap_fixture
 docker run --rm --network none -v "${PROJECT}_fixtures:/fixture" -v "$PWD/tests/fixtures/device:/tools:ro" python:3.13-alpine python -B /tools/xlsx.py create
 docker run --rm --network none -v "${PROJECT}_fixtures:/fixture" -v "$PWD/tests/fixtures/device:/tools:ro" python:3.13-alpine python -B /tools/material.py create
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
 check_service_logs
}
