#!/bin/sh
# Run from the repository root. Use only a new, private development project.
set -eu
code=${1:?supply the additional role code}
out=${EVIDENCE_DIR:?supply a new absolute evidence directory}
case "$out" in /*) ;; *) exit 2 ;; esac
case "$code" in *[!a-z0-9._]*|"") exit 2 ;; esac
unset DEPLOY_FILE DEPLOY_PROJECT RETIRE_ROLES RETIRE_MODULES COMPOSE_PROFILES COMPOSE_FILE
unset STONE_ENV STONE_DB SITE_ORIGIN COOKIE_NAME LOCAL_HTTP SESSION_ABSOLUTE SESSION_IDLE
mkdir "$out"
export DEV_PROJECT="slcheck-$(date +%s)-$$-role"
export STONE_TAG="$DEV_PROJECT" WEB_PORT=${ACCEPTANCE_PORT:-$((24000+$$%10000))}
python_tree(){
  docker run --rm -i --network none -v "$PWD:/tree:ro" -v "$out:/out" python:3.13-alpine python -B "$@"
}
python_tree /tree/tools/tree.py base
cd "$out/source"
PROJECT=$DEV_PROJECT MODE=development OVERLAY=deploy/dev.yaml STONE_DB=stone
. ./tools/stack.sh
test -z "$(docker ps -a -q --filter "label=com.docker.compose.project=$PROJECT")"
test -z "$(docker volume ls -q --filter "name=^${PROJECT}_")"
test -z "$(docker network ls -q --filter "name=^${PROJECT}_")"
cleanup(){
  rc=$?
  trap - EXIT
  compose --profile maintenance down -v --remove-orphans >>"$out/cleanup.log" 2>&1 || rc=1
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 2' HUP INT TERM
step(){
  echo "[$1] $2"
  make "$2" >"$out/$1.log" 2>&1 || { tail -18 "$out/$1.log"; exit 1; }
}
# The projection contains identifiers and checksums only, never credential material.
prior(){
 sql -c "select
 (select md5(string_agg(row(id,username,display_name,status,auth_version,version)::text,',' order by id)) from users),
 (select md5(string_agg(row(id,role_id,user_id,status,version,accepted_role_version)::text,',' order by id)) from grants),
 (select md5(string_agg(row(id,code,status,version,name)::text,',' order by id)) from roles where code<>'$code'),
 (select md5(string_agg(row(rp.id,rp.role_id,rp.permission_id,rp.retired_at,rp.introduced_version)::text,',' order by rp.id)) from role_permissions rp join roles r on r.id=rp.role_id where r.code<>'$code'),
 (select md5(string_agg(row(id,code,status,definition_version)::text,',' order by id)) from permissions),
 (select count(*) from grant_scope_groups),(select count(*) from grant_scope_conditions),browser_min_revision
 from authorization_state"
}
snapshot(){
 prior
 sql -c "select revision,catalog_digest,(select count(*) from audit_logs),(select count(*) from roles),
 (select count(*) from role_permissions) from authorization_state;
 select r.id,r.version,r.status,p.id,rp.id,rp.introduced_version,rp.retired_at is null from roles r
 join role_permissions rp on r.id=rp.role_id join permissions p on p.id=rp.permission_id where r.code='$code' order by rp.id"
}
active(){
 sql -c "select rp.id from roles r join role_permissions rp on r.id=rp.role_id join permissions p on rp.permission_id=p.id
 where r.code='$code' and r.type='BUILTIN' and r.status='ENABLED' and p.id='$permission' and rp.retired_at is null"
}
inject(){
 python_tree - "$code" <<'PY'
from pathlib import Path
import json,sys
code=sys.argv[1]
path="server/internal/access/roles.go"
source=Path("/out/source")
file=source/path
old=file.read_text()
needle="return []Role{\n"
assert old.count(needle)==1
extra='\t\t{Code: '+json.dumps(code)+', Name: "授权审计查阅员", Description: "查询授权变更记录及详情", Permissions: []string{AuditAuthorizationRead}},\n'
file.write_text(old.replace(needle,needle+extra))
PY
}
compare(){
 python_tree - "$1" <<'PY'
import sys,json,hashlib,stat
from pathlib import Path
a=json.loads(Path("/out/frozen.json").read_text())
root=Path("/out/source")
b={str(p.relative_to(root)):[stat.S_IMODE(p.stat().st_mode),hashlib.sha256(p.read_bytes()).hexdigest()] for p in root.rglob("*") if p.is_file()}
diff=sorted(k for k in a.keys()|b.keys() if a.get(k)!=b.get(k))
assert diff==([sys.argv[1]] if sys.argv[1] else []),diff
print("input changes",diff)
PY
}
exercise(){
 printf '%s\n' "$secret" | docker run --rm -i --init --shm-size=1g --network "container:$(compose ps -q web)" \
   -v "$PWD/tools/acceptance.mjs:/workspace/web/acceptance.mjs:ro" -e WEB_PORT \
   "stone-links-browser:$STONE_TAG" node acceptance.mjs "$1" "$code"
}
definition=server/internal/access/roles.go
cp "$definition" "$out/original.go"
step start dev
step initial-status status
test "$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/var/lib/postgresql/data"}}{{.Name}}{{end}}{{end}}' "$(compose ps -q postgres)")" = "${PROJECT}_pgdata"
secret=$(docker run --rm --network none golang:1.25.5-bookworm openssl rand -hex 24)
printf '%s\n' "$secret" | ./stone create admin --username ops.first --name 初始维护人员
docker build -q -t "stone-links-browser:$STONE_TAG" -f deploy/browser.Dockerfile .
exercise setup
permission=$(sql -c "select id from permissions where code='identity.audit.authorization.read' and status='ACTIVE'")
test -n "$permission"
test "$(sql -c "select count(*) from roles where code='$code'")" = 0
snapshot > "$out/before.txt"
prior > "$out/original-data.txt"
inject
compare "$definition"
step add migrate
grep -x 'migration applied=0' "$out/add.log"
prior >"$out/existing-data.txt"
cmp "$out/original-data.txt" "$out/existing-data.txt"
first=$(active)
test -n "$first"
snapshot >"$out/added.txt"
python_tree - <<'PY'
from pathlib import Path
def counts(key):
    row=Path("/out/"+key+".txt").read_text().splitlines()[1].split("|")
    return [int(x) for x in [row[0],*row[2:]]]
before,added=counts("before"),counts("added")
assert added==[n+1 for n in before],(before,added)
print("revision, audits, roles, associations",before,added)
PY
step repeat migrate
grep -x 'migration applied=0' "$out/repeat.log"
snapshot >"$out/repeated.txt"
cmp "$out/added.txt" "$out/repeated.txt"
step single-sync sync-catalog
step restart-stop down
step restart dev
step after-restart status
snapshot >"$out/restarted.txt"
cmp "$out/added.txt" "$out/restarted.txt"
exercise grants
snapshot > "$out/pre-retire.txt"
cp "$out/original.go" "$definition"
compare ""
if make sync-catalog > "$out/unconfirmed.log" 2>&1; then echo "retirement without consent"; exit 1; fi
snapshot >"$out/unconfirmed.txt"
cmp "$out/pre-retire.txt" "$out/unconfirmed.txt"
export RETIRE_ROLES="$code"
step retire sync-catalog
unset RETIRE_ROLES
step retired dev
test -z "$(active)"
snapshot >"$out/retired.txt"
exercise retired
inject
compare "$definition"
step reinstall migrate
step reinstalled dev
second=$(active)
test -n "$second" && test "$first" != "$second" || exit 1
test "$(sql -c "select count(*) from role_permissions where id='$first' and retired_at is not null")" = 1
test "$(sql -c "select count(*) from grants g join roles r on g.role_id=r.id where r.code='$code' and g.status='ACTIVE' and g.accepted_role_version<r.version")" = 1
exercise reinstalled
snapshot >"$out/reinstalled.txt"
step stop down
cp "$out/original.go" "$definition"
compare ""
python_tree /tree/tools/tree.py check
echo "PASS third role $code"
