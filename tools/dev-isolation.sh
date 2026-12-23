#!/bin/sh
set -eu
# Local-mode smoke checks get their own networks, loopback ports and volumes.
test "$STONE_ENV" = verify
unset STONE_ENV STONE_DB SITE_ORIGIN
browser_image="stone-links-browser:$STONE_TAG"
export STONE_TAG="$STONE_TAG-dev"
first="sl-dev-$(date +%s)-$$-a"
second="sl-dev-$(date +%s)-$$-b"
base=$((20000+$$%14500*2))
dc_dev(){
 project=$1;shift
 docker compose --env-file /dev/null -p "$project" -f compose.yaml -f deploy/dev.yaml "$@"
}
drop_dev(){
 dc_dev "$1" --profile maintenance down -v --remove-orphans
}
for name in "$first" "$second";do
 for volume in pgdata app-secrets owner-secrets catalog-secrets database-secrets;do
  if docker volume inspect "${name}_$volume" >/dev/null 2>&1;then echo "existing development project";exit 1;fi
 done
 if [ -n "$(dc_dev "$name" ps -aq)" ];then echo "existing development environment";exit 1;fi
done
trap 'drop_dev "$first";drop_dev "$second"' EXIT
trap 'exit 2' HUP INT TERM
localdev(){
 DEV_PROJECT="$1" WEB_PORT="$2" sh tools/dev.sh "$3"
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
localdev "$first" "$base" dev & pid=$!
localdev "$second" "$((base+1))" dev
wait "$pid"
test "$(dc_dev "$first" port web 5173)" != "$(dc_dev "$second" port web 5173)"
for name in "$first" "$second";do
 test "$(dc_dev "$name" exec -T postgres psql -XqAt -U postgres -d stone -c 'select count(*) from users')" = 0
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
