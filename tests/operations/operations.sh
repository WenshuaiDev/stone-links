#!/bin/sh
# Sourced in an isolated, uniquely named test project with a migrated D0.
invalid_config(){
  if compose run -T --rm --no-deps -e "$1" server status > "$EVIDENCE_DIR/invalid" 2>&1; then
    echo "unexpected config success ${1%%=*}";return 1
  fi
  grep -q 'stone-links:' "$EVIDENCE_DIR/invalid"
  echo "G02 refused ${1%%=*}"
}
for param in DIGEST_KEY_FILE=/absent DENY_LIST=/absent FAILURE_LIMIT=-1 SESSION_IDLE=0s SESSION_IDLE=31m SESSION_ABSOLUTE=5m LOCAL_HTTP=true SITE_ORIGIN=http://web SITE_ID=invalid.id COOKIE_NAME=bad; do invalid_config "$param"; done
rm -f "$EVIDENCE_DIR/invalid"
# A one-off process has database credentials but no ready server on loopback.
if bootstrap_password | compose run -T --rm --no-deps --entrypoint /stone server create admin --username ops.offline --name 演练 >"$EVIDENCE_DIR/offline.log" 2>&1; then exit 1; fi
grep -q '服务未就绪' "$EVIDENCE_DIR/offline.log"
if compose run -T --rm --no-deps --entrypoint /stone server transfer admin </dev/null >"$EVIDENCE_DIR/offline-transfer.log" 2>&1; then exit 1; fi
grep -q '服务未就绪' "$EVIDENCE_DIR/offline-transfer.log"
if compose run -T --rm --no-deps server transfer-admin </dev/null; then exit 1; fi
if bootstrap_password | compose run -T --rm --no-deps -e ADMIN_USERNAME=admin -e ADMIN_NAME=演练 server bootstrap-admin; then exit 1; fi
compose up -d --no-build server
ready
# Empty installations may start, but a mismatched schema must block creation.
sql -c "insert into goose_db_version(version_id,is_applied) values(999999,true)"
if compose exec -T postgres wget -qO- http://server:8080/readyz >/dev/null 2>&1;then echo "unexpected schema ready";exit 1;fi
if bootstrap_fixture >"$EVIDENCE_DIR/unready.log" 2>&1; then exit 1; fi
grep -q '服务未就绪' "$EVIDENCE_DIR/unready.log"
sql -c 'delete from goose_db_version where version_id=999999'
ready
test "$(sql -c 'select count(*) from users')" = 0
echo 'OP07 wrong migration blocked, original migration list ready'
echo 'A01 stopped, legacy command and unready schema blocked'
if sed -n '3p' deploy/config/password-deny-v1.txt | compose exec -T server /stone create admin --username admin --name 演练 >"$EVIDENCE_DIR/denied.log" 2>&1;then exit 1;fi
grep -q 'PASSWORD_POLICY' "$EVIDENCE_DIR/denied.log"
test "$(sql -c 'select count(*) from users')" = 0
echo 'A03 packaged deny list enforced by CLI'
# Race two independent CLI processes against the same running instance.
bootstrap_fixture >"$EVIDENCE_DIR/init-a.log" 2>&1 & a=$!
bootstrap_fixture >"$EVIDENCE_DIR/init-b.log" 2>&1 & b=$!
success=0
if wait "$a"; then success=$((success+1)); fi
if wait "$b"; then success=$((success+1)); fi
test "$success" -eq 1
test "$(sql -c "select count(*) from users where version=1 and auth_version=1 and exists(select 1 from grants g where g.user_id=users.id and g.accepted_role_version>0 and g.status='ACTIVE')")" = 1
test "$(sql -c "select count(*) from grants where system_managed and status='ACTIVE' and valid_until is null")" = 1
test "$(sql -c "select count(*) from audit_logs where action='BootstrapAdmin' and result='SUCCESS'")" = 1
for name in admin second; do
 if compose exec -T server /stone create admin --username "$name" --name 演练 </dev/null >"$EVIDENCE_DIR/repeat.log" 2>&1; then exit 1; fi
 grep -q '已经完成首位账号初始化' "$EVIDENCE_DIR/repeat.log"
done
echo 'A01 one CLI winner, two repeats rejected'
recover(){
 bootstrap_password | DEPLOY_FILE=/dev/null DEPLOY_PROJECT="$PROJECT" ADMIN_ID="$id" \
   CONFIRM_ENV="$STONE_ENV" CONFIRM_ID="$1" REASON="$2" ./stone recover admin
}
sql -c "insert into users(username,display_name,status,password_hash)
 select 'cli-'||kind,kind,
 case when kind='d' then 'USER_STATUS_DISABLED' else 'USER_STATUS_ENABLED' end,
 case when kind<>'h' then password_hash end from users cross join unnest(array['u','d','h']) kind where username='admin';
 insert into grants(subject_kind,issuer,subject_id,user_id,role_id,accepted_role_version,status,remark)
 select 'USER','identity',u.id::text,u.id,r.id,r.version,'ACTIVE','恢复演练'
 from users u cross join roles r
 where u.username like 'cli-%' and (r.code='identity.member' or (r.code='identity.admin' and u.username<>'cli-u'));
 with scopes as (
   insert into grant_scope_groups(grant_id,role_id,role_permission_id,permission_id,scope_domain,position)
   select g.id,g.role_id,rp.id,p.id,p.scope_domain,1 from grants g join users u on g.user_id=u.id
   join role_permissions rp on rp.role_id=g.role_id and rp.retired_at is null
   join permissions p on rp.permission_id=p.id and p.scope_required where u.username like 'cli-%' returning id)
 insert into grant_scope_conditions(group_id,scope_code,scope_version,parameters,position)
 select id,'identity.user.all_accounts',1,'{\"none\":{}}',1 from scopes"
for id in $(sql -c "select id from users where username like 'cli-%' union all select gen_random_uuid()"); do
 if recover "$id" negative; then exit 1;fi
done
test "$(sql -c 'select count(*) from users where version=1 and auth_version=1')" = 4
sql -c "update users set status='USER_STATUS_DISABLED' where username='admin'"
if compose run --rm -T --no-deps server status;then exit 1;fi
if compose exec -T server /stone create admin </dev/null >"$EVIDENCE_DIR/no-admin.log" 2>&1; then exit 1; fi
grep -q '没有可用维护账号' "$EVIDENCE_DIR/no-admin.log"
sql -c "update users set status='USER_STATUS_ENABLED' where username='admin';
 delete from grant_scope_conditions c using grant_scope_groups s, grants g, users u
 where c.group_id=s.id and s.grant_id=g.id and g.user_id=u.id and u.username like 'cli-%';
 delete from grant_scope_groups s using grants g, users u where s.grant_id=g.id and g.user_id=u.id and u.username like 'cli-%';
 delete from grants where user_id in(select id from users where username like 'cli-%');
 delete from users where username like 'cli-%'"
echo 'A02 rejected member, disabled, pending account, unknown, deployment blocked with no permanent maintainer'
id=$(sql -c "select id from users")
if recover "" test || recover "$id" ""; then exit 1;fi
docker run --rm --network none -v "${PROJECT}_fixtures:/fixture" golang:1.25.5-bookworm sh -ec 'umask 077; cp /fixture/admin /fixture/previous; openssl rand -hex 24 > /fixture/admin'
migrate_and_sync
compose run --rm -T --no-deps server status
compose up -d --no-build server web
ready
for service in server postgres redis web; do
 test "$(docker inspect -f '{{len .HostConfig.PortBindings}}' "$(compose ps -q "$service")")" = 0
done
echo 'A02 maintenance event, G06 migrations, F02 no unintended published ports'
harness node /checks/operations/operations.mjs >"$EVIDENCE_DIR/ops-http.log" 2>&1 & client=$!
await_client(){
 n=0
 while [ ! -e "$EVIDENCE_DIR/wait-$1" ];do
   n=$((n+1))
   if [ "$n" -ge 120 ] || ! kill -0 "$client" 2>/dev/null; then cat "$EVIDENCE_DIR/ops-http.log";return 1;fi
   sleep 0.25
 done
}
resume_client(){
 : >"$EVIDENCE_DIR/done-$1"
}
await_client recover
recover "$id" "DR-test"
test "$(sql -c "select version||':'||auth_version from users where exists(select 1 from grants g where g.user_id=users.id and g.accepted_role_version>0 and g.status='ACTIVE') and status='USER_STATUS_ENABLED'")" = "2:2"
test "$(sql -c "select count(*) from audit_logs where action='RecoverAdmin' and result='SUCCESS'")" = 1
resume_client recover
await_client transfer
successor=$(sql -c "select id from users where username='successor'")
test -n "$successor"
handover(){
 { printf '%s\n' "$STONE_ENV" "$1" "$2" "$3" 'handover-check'; bootstrap_password; } |
   DEPLOY_FILE=/dev/null DEPLOY_PROJECT="$PROJECT" ./stone transfer admin
}
if handover "$id" "$successor" "$id" >"$EVIDENCE_DIR/transfer-rejected.log" 2>&1; then exit 1; fi
test "$(sql -c "select count(*) from audit_logs where action='TransferAdmin' and source='CLI' and result='FAILURE' and reason='INVALID_ARGUMENT'")" = 1
handover "$id" "$successor" "$successor"
test "$(sql -c "select user_id from grants where system_managed and status='ACTIVE'")" = "$successor"
resume_client transfer
await_client handback
if handover "$id" "$successor" "$successor" >"$EVIDENCE_DIR/transfer-former.log" 2>&1; then exit 1; fi
handover "$successor" "$id" "$id"
test "$(sql -c "select user_id from grants where system_managed and status='ACTIVE'")" = "$id"
test "$(sql -c "select count(*) from audit_logs where action='TransferAdmin' and source='CLI' and category='AUTHORIZATION' and result='SUCCESS' and revision_after=revision_before+1")" = 2
resume_client handback
await_client restart
compose restart server
ready
resume_client restart
for dependency in postgres redis; do
 await_client "$dependency-down"
 compose stop "$dependency"
 resume_client "$dependency-down"
 await_client "$dependency-up"
 compose start "$dependency"
 ready
 resume_client "$dependency-up"
done
await_client rebuild
compose up -d --wait --force-recreate redis
ready
resume_client rebuild
await_client backup
# Keep both backup and restore in the disposable Postgres container. No files
# with password hashes are sent to the host or retained as evidence.
compose exec -T postgres pg_dump -U postgres --format=custom -f /dev/shm/point.dump stone_test
audit_count=$(sql -c 'select count(*) from audit_logs')
resume_client backup
await_client drain
start=$(date +%s)
compose stop -t 10 server
elapsed=$(($(date +%s)-start))
test "$elapsed" -le 10
test "$(docker inspect -f '{{.State.ExitCode}}' "$(compose ps -aq server)")" = 0
await_client restore
echo "F08 server drained in ${elapsed}s"
compose logs --no-color server web > "$EVIDENCE_DIR/outage-service.log"
sql -F '|' -c "select request_id,client_request_id,action,result,reason,occurred_at,change_summary->>'versionBefore',change_summary->>'versionAfter',actor_id,target_id from audit_logs order by occurred_at" > "$EVIDENCE_DIR/pre-restore-audit.txt"
compose exec -T postgres sh -ec 'pg_restore -U postgres --exit-on-error --clean --if-exists -d stone_test /dev/shm/point.dump && rm /dev/shm/point.dump'
test "$(sql -c 'select count(*) from audit_logs')" = "$audit_count"
sql -c 'update password_tokens set revoked_at=clock_timestamp() where revoked_at is null and consumed_at is null'
export STONE_ENV=verify_after_restore
migrate_and_sync
compose up -d --force-recreate --no-deps server
ready
resume_client restore
if ! wait "$client";then cat "$EVIDENCE_DIR/ops-http.log"; exit 1;fi
cat "$EVIDENCE_DIR/ops-http.log"
rm -f "$EVIDENCE_DIR"/wait-* "$EVIDENCE_DIR"/done-*
compose run --rm -T --no-deps server status
compose run --rm -T --no-deps server cleanup
compose run --rm -T --no-deps server cleanup
echo "F06 restored audit_count=$audit_count"
