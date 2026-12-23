#!/bin/sh
# Inspect the images used by the contract, browser and load tests, without a rebuild.
set -eu
. ./tools/lib/common.sh
. ./tools/lib/images.sh
server="stone-links-server:$STONE_TAG"
web="stone-links-web:$STONE_TAG"
ids=$(docker image inspect --format '{{.Id}}' "$server" "$web")
test "$ids" = "$(cat "$EVIDENCE_DIR/images.txt")" || fail '验收期间镜像发生变化'
docker image save "$server" "$web" |
  docker run -i --rm --network none -v "$PWD/tools/check:/checks:ro" python:3.13-alpine python -B /checks/layers.py
go_checks go list -mod=readonly -deps ./cmd/server ./cmd/stone >"$EVIDENCE_DIR/go-deps.txt"
if grep -Eq '/(fixtures|tests|extensions)/' "$EVIDENCE_DIR/go-deps.txt"; then fail '发布程序包含测试依赖'; fi
grep -qx 'stone-links/server/internal/modules/device' "$EVIDENCE_DIR/go-deps.txt"
go_checks go list -mod=readonly -deps -f '{{.ImportPath}} {{join .Imports ","}}' ./cmd/server ./cmd/stone >"$EVIDENCE_DIR/go-imports.txt"
cp web/pnpm-lock.yaml server/go.sum buf.lock "$EVIDENCE_DIR/"
docker run --rm --network none "stone-links-tools:$STONE_TAG" pnpm list --prod --depth Infinity --json >"$EVIDENCE_DIR/runtime-npm.json"
sh tools/test/run.sh release --reuse
