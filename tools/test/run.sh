#!/bin/sh
set -eu
. ./tools/lib/common.sh
. ./tools/lib/images.sh
check_environment
if [ "${2:-}" != --reuse ]; then
  prepare_evidence "$1"
  case "$1" in
    test-integration) ;;
    test-contract|test-e2e|test-performance)
      production
      image tools
      if [ "$1" = test-performance ]; then image browser; fi ;;
    *) exit 2 ;;
  esac
fi

scenario() {
  case "$1" in
    device-*) output="$EVIDENCE_DIR/device/${1#device-}" ;;
    *) output="$EVIDENCE_DIR/$1" ;;
  esac
  mkdir -p "$output"
  step "运行 $1"
  EVIDENCE_DIR="$output" sh tools/test/isolated.sh "$1" >"$output.log" 2>&1 || {
    tail -50 "$output.log"
    fail "$1 未通过，请检查 $output.log"
  }
  if grep -E -- '--- SKIP:|[1-9][0-9]* (skipped|todo|pending)|\[skipped\]' "$output.log" >/dev/null; then
    fail "$1 存在跳过的测试"
  fi
  grep -E '^(PASS |ok[[:space:]]|.{0,12}Tests  |Browser suite|\{"label"|[A-Z][0-9][0-9] )' "$output.log" | tail -20 || :
  printf 'PASS %s\n' "$1"
}

case "$1" in
  test-integration)
    docker volume create "$GO_MOD_VOLUME" >/dev/null
    docker volume create "$GO_BUILD_VOLUME" >/dev/null
    scenario integration ;;
  test-contract)
    for group in contract security boundaries rbac device-api; do scenario "$group"; done
    ;;
  test-e2e)
    image browser
    for engine in chromium webkit; do
      for suite in "$engine" "rbac-$engine" "layout-$engine" "device-$engine"; do scenario "$suite"; done
    done
    if [ "${2:-}" != --reuse ]; then scenario operations; sh tests/operations/dev-isolation.sh; fi ;;
  test-performance)
    for suite in performance authorization device-performance; do scenario "$suite"; done ;;
  operations) scenario operations; sh tests/operations/dev-isolation.sh ;;
  release) scenario release ;;
  *) exit 2 ;;
esac

case "$1" in
  test-integration|test-contract|test-e2e|test-performance)
    docker run --rm --network none -v "$PWD:/tree:ro" -v "$EVIDENCE_DIR:/out:ro" \
      python:3.13-alpine python -B /tree/tools/test/report.py "${1#test-}" ;;
esac
