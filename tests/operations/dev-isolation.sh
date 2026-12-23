#!/bin/sh
set -eu
# Local-mode smoke checks get their own networks, loopback ports and volumes.
test "$STONE_ENV" = verify
unset STONE_ENV STONE_DB SITE_ORIGIN
make -s >"$EVIDENCE_DIR/commands.txt"
make -s help >"$EVIDENCE_DIR/help.txt"
cmp "$EVIDENCE_DIR/commands.txt" "$EVIDENCE_DIR/help.txt"
commands=$(awk '/^  make /{print $2}' "$EVIDENCE_DIR/help.txt" | LC_ALL=C sort)
expected=$(printf '%s\n' help dev status logs down generate check test test-integration test-contract test-e2e test-performance build verify | LC_ALL=C sort)
test "$commands" = "$expected"
test "$(awk '/^\.PHONY:/{for(i=2;i<=NF;i++)print $i}' Makefile | LC_ALL=C sort)" = "$expected"
echo 'G01 default help and public targets verified'
browser_image="stone-links-browser:$STONE_TAG"
export STONE_TAG="$STONE_TAG-dev"
first="slcheck-$(date +%s)-$$-a"
second="slcheck-$(date +%s)-$$-b"
deployment="slcheck-$(date +%s)-$$-deployment"
base=$((20000+$$%14500*2))
. ./tools/test/environment.sh
assert_fresh_dev "$first"
assert_fresh_dev "$second"
assert_fresh_dev "$deployment"
deployment_compose() (
 MODE=production PROJECT=$deployment OVERLAY=deploy/compose/production.yaml DEPLOY_FILE=/dev/null
 compose "$@"
)
cleanup_projects() {
 result=$?
 trap - EXIT
 drop_dev "$first" || result=1
 drop_dev "$second" || result=1
 deployment_compose --profile maintenance down -v --remove-orphans || result=1
 exit "$result"
}
trap cleanup_projects EXIT
trap 'exit 2' HUP INT TERM
localdev(){
 case "$3" in
   migrate|sync-catalog|cleanup) DEV_PROJECT="$1" WEB_PORT="$2" ./stone "$3" ;;
   *) DEV_PROJECT="$1" WEB_PORT="$2" make "$3" ;;
 esac
}
marker(){
 dc_dev "$1" exec -T redis redis-cli set check "$1" EX 300
 dc_dev "$1" exec -T postgres psql -Xq -v ON_ERROR_STOP=1 -U postgres -d stone -c "create table run_marker(label text);insert into run_marker values('$1')"
}
check_marker(){
 test "$(dc_dev "$1" exec -T postgres psql -XqAt -U postgres -d stone -c 'select label from run_marker')" = "$1"
}
dev_browser(){
 docker run --rm --init --shm-size=1gb --network "container:$(dc_dev "$second" ps -q web)" \
  "$browser_image" node -e '
   const {chromium}=require("@playwright/test")
   ;(async()=>{
     const browser=await chromium.launch()
     const page=await browser.newPage()
     await page.goto("http://127.0.0.1:5173")
     await page.getByText("开发服务 · "+process.argv[1],{exact:true}).waitFor({timeout:12000})
     await browser.close()
   })().catch(()=>{console.error("readiness label not found");process.exit(1)})
  ' "$1"
}
# Compose down removes container labels along with the containers. Retained
# volumes must still prevent accidental provisioning by another environment.
deployment_compose create --no-build postgres
deployment_compose down
docker volume inspect "${deployment}_pgdata" "${deployment}_database-secrets" >/dev/null
for action in dev migrate; do
 log="$EVIDENCE_DIR/retained-$action.log"
 if localdev "$deployment" "$base" "$action" >"$log" 2>&1; then
   echo "retained deployment volumes accepted by $action"
   exit 1
 fi
 grep -q '配置不符' "$log"
done
test -z "$(deployment_compose ps -aq)"
docker run --rm --network none -v "${deployment}_pgdata:/data:ro" -v "${deployment}_database-secrets:/db:ro" \
  golang:1.25.5-bookworm sh -ec 'test ! -e /db/password && test ! -e /data/PG_VERSION'
localdev "$first" "$base" migrate
localdev "$first" "$base" dev & pid=$!
localdev "$second" "$((base+1))" dev
wait "$pid"
test "$(dc_dev "$first" port web 5173)" != "$(dc_dev "$second" port web 5173)"
for name in "$first" "$second";do
 test "$(dc_dev "$name" exec -T postgres psql -XqAt -U postgres -d stone -c 'select count(*) from users')" = 0
 dc_dev "$name" exec -T web node -e '
    (async () => {
      const page = await (await fetch("http://127.0.0.1:5173")).text()
      if (!page.includes("/src/main.tsx")) throw Error("missing system entry")
      const response = await fetch("http://127.0.0.1:5173/api/device/v1/groups/list", {headers:{Accept:"application/protojson"}})
      if (response.status !== 401) throw Error("missing device route")
    })().catch(e => {console.error(e.message);process.exitCode=1})'
 marker "$name";check_marker "$name"
done
DEV_PROJECT="$first" ./stone help | grep -q 'create admin'
test "$(DEV_PROJECT="$first" ./stone version)" = "stone $STONE_TAG"
if DEPLOY_FILE=/dev/null DEPLOY_PROJECT="$first" ./stone create admin </dev/null >"$EVIDENCE_DIR/wrong-project.log" 2>&1; then exit 1; fi
grep -q '配置不符' "$EVIDENCE_DIR/wrong-project.log"
docker run --rm --network none golang:1.25.5-bookworm openssl rand -hex 24 |
  DEV_PROJECT="$first" WEB_PORT="$base" ./stone create admin --username ops.first --name 甲
test "$(dc_dev "$first" exec -T postgres psql -XqAt -U postgres -d stone -c 'select username from users')" = ops.first
test "$(dc_dev "$second" exec -T postgres psql -XqAt -U postgres -d stone -c 'select count(*) from users')" = 0
docker run --rm --network none golang:1.25.5-bookworm openssl rand -hex 24 |
  DEV_PROJECT="$second" WEB_PORT="$((base+1))" ./stone create admin --username ops.second --name 乙
test "$(dc_dev "$second" exec -T postgres psql -XqAt -U postgres -d stone -c 'select username from users')" = ops.second
echo "A01 stone targets independent development projects"
localdev "$first" "$base" status
localdev "$first" "$base" sync-catalog
localdev "$first" "$base" cleanup
localdev "$first" "$base" down
if DEPLOY_FILE=/dev/null DEPLOY_PROJECT="$first" ./stone version >"$EVIDENCE_DIR/retained-development.log" 2>&1; then exit 1; fi
grep -q '配置不符' "$EVIDENCE_DIR/retained-development.log"
echo 'G08 retained deployment and development volumes isolated'
if DEV_PROJECT="$first" ./stone create admin </dev/null; then exit 1; fi
test "$(DEV_PROJECT="$first" ./stone version)" = "stone $STONE_TAG"
localdev "$first" "$base" dev
check_marker "$first"
drop_dev "$first"
check_marker "$second"
test "$(dc_dev "$second" exec -T redis redis-cli get check)" = "$second"
dev_browser 已就绪
dc_dev "$second" stop redis
dev_browser 未就绪
dc_dev "$second" start redis
dev_browser 已就绪
echo "G01 G08 isolated loopback ports $base $((base+1)), volume marker and Chromium readiness transitions passed"
