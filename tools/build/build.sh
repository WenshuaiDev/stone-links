#!/bin/sh
set -eu
. ./tools/lib/common.sh
. ./tools/lib/images.sh
export STONE_TAG=${STONE_TAG:-local}
step "构建生产镜像 $STONE_TAG"
production "$@"
docker run --rm --network none --entrypoint /stone "stone-links-server:$STONE_TAG" help | grep -F 'create admin'
docker run --rm --network none --entrypoint /stone "stone-links-server:$STONE_TAG" version | grep -F -- "$STONE_TAG"
for component in stone-links-server stone-links-web;do
  docker image inspect -f '{{.Id}} {{.Architecture}} {{.Size}}' "$component:$STONE_TAG"
  if docker history --no-trunc --format '{{.CreatedBy}}' "$component:$STONE_TAG" | grep -qiE 'openapi|swagger|postgres://[^ ]+@|BEGIN .*PRIVATE KEY'; then
    echo "unsafe layer $component"; exit 1
  fi
done
if find api server web/src deploy -iname '*openapi*' -o -iname '*swagger*' | grep -q .;then exit 1;fi
