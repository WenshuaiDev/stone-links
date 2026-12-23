#!/bin/sh
# Exercise the actual local entry points, including the Vite proxy. No regular
# development volumes, test secrets or browser profiles are shared.
set -eu
test "$STONE_ENV" = verify
unset STONE_ENV STONE_DB SITE_ORIGIN
export STONE_ENTRY=device STONE_TAG="$STONE_TAG-vite"
export DEV_PROJECT="slcheck-$(date +%s)-$$-vite" WEB_PORT=$((41000+$$%7000))
PROJECT=$DEV_PROJECT MODE=development OVERLAY=deploy/dev.yaml
. ./tools/stack.sh
assert_fresh_dev(){
 test -z "$(compose --profile maintenance ps -aq)"
 test -z "$(docker volume ls -q --filter "name=^${PROJECT}_")"
 test -z "$(docker network ls -q --filter "name=^${PROJECT}_")"
}
assert_fresh_dev
finish_dev(){
 result=$?
 trap - EXIT
 compose --profile maintenance down -v --remove-orphans || result=1
 exit "$result"
}
trap finish_dev EXIT
make migrate
make dev
make status
compose exec -T web node -e '
 async function probe(){
  const base="http://127.0.0.1:5173"
  const html=await (await fetch(base+"/")).text()
  if(!html.includes("/src/device.tsx"))throw Error("missing device entry")
  const response=await fetch(base+"/api/device/v1/groups/list",{headers:{Accept:"application/protojson"}})
  if(response.status!==401)throw Error("unexpected Vite status "+response.status)
 }
 probe().catch(e=>{console.error(e.message);process.exitCode=1})'
make cleanup
make down
echo 'V02 device development migration, Vite, status and cleanup'
