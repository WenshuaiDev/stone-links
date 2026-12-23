migrate_and_sync
test "$(sql -c "select count(*) from users")" = 0
test "$(sql -c "select count(*) from grants")" = 0
test "$(sql -c "select count(*) from pg_tables where schemaname='public' and tablename not in ('identity_guard','users','audit_logs','password_tokens','goose_db_version','roles','permissions','role_permissions','permission_dependencies','scope_versions','grants','grant_scope_groups','grant_scope_conditions','authorization_state','device_db_version','devices','device_groups','device_group_members','device_references','device_events','device_scope_state','device_operations','device_batches','device_batch_items','device_export_jobs','device_catalog_events','device_catalog_impacts','device_link_intervals','device_material_collections','device_material_deliveries','device_material_objects','device_material_parts','device_material_uploads','device_material_versions','device_materials','device_model_first_use','device_model_references','device_models','device_split_drafts','device_split_parts','device_tree_root','device_type_paths','device_types')")" = 0
sql -c "select revision,catalog_digest from authorization_state" > "$EVIDENCE_DIR/catalog.txt"
sql -c "select version_id,is_applied from goose_db_version order by id" > "$EVIDENCE_DIR/migration.txt"
compose up -d --no-build server web
ready
# Use the deployment launcher against this already running isolated project.
if DEV_PROJECT="$PROJECT" ./stone create admin </dev/null >"$EVIDENCE_DIR/wrong-project.log" 2>&1; then exit 1; fi
grep -q '配置不符' "$EVIDENCE_DIR/wrong-project.log"
if SITE_ORIGIN=https://other.invalid DEPLOY_FILE=/dev/null DEPLOY_PROJECT="$PROJECT" ./stone create admin </dev/null >"$EVIDENCE_DIR/wrong-site.log" 2>&1; then exit 1; fi
grep -q '配置不符' "$EVIDENCE_DIR/wrong-site.log"
bootstrap_password | DEPLOY_FILE=/dev/null DEPLOY_PROJECT="$PROJECT" ./stone create admin --username ops.release --name 发布验收
harness node /checks/release/release.mjs
