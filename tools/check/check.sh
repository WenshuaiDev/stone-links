#!/bin/sh
set -eu
. ./tools/lib/common.sh
. ./tools/lib/images.sh
check_environment
unset GEN_FIXTURE

frontend() {
  docker run --rm -v "$PWD/web/src:/workspace/web/src:ro" -v "$PWD/web/tests:/workspace/web/tests:ro" \
    -v "$PWD/web/tsconfig.json:/workspace/web/tsconfig.json:ro" -v "$PWD/web/vite.config.ts:/workspace/web/vite.config.ts:ro" \
    -v "$PWD/web/playwright.config.ts:/workspace/web/playwright.config.ts:ro" "stone-links-tools:$STONE_TAG" pnpm run "$1"
}

quality() {
  step '检查 Proto、规范及双端生成物'
  sh tools/build/generate.sh check-generated
  docker run --rm -v "$PWD:/workspace:ro" -v stoneauth-buf:/root/.cache/buf "stone-gen:$STONE_TAG" buf lint
  step '检查 Go 格式与静态分析'
  go_checks sh -ec '
    out=$(gofmt -l cmd internal migrations tests)
    if [ -n "$out" ]; then echo "$out"; exit 1; fi
    go vet -mod=readonly ./...
    go vet -mod=readonly -tags integration ./...
  '
  step '检查前端代码与类型'
  frontend lint
  frontend typecheck
}

unit_tests() {
  step '后端单元、架构及竞态检查'
  go_checks go test -mod=readonly -race -count=1 -v ./...
  step '前端单元测试'
  frontend test
}

image tools
case "$1" in
  check) quality; unit_tests ;;
  test) unit_tests ;;
  *) exit 2 ;;
esac
