#!/bin/sh
set -eu
. ./tools/lib/common.sh
. ./tools/lib/images.sh
check_environment
unset ACQUISITION_BROWSER ACQUISITION_LOAD
if [ "${2:-}" = --reuse ]; then
  unset ACQUISITION_CASE
else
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

acquisition_cases() {
  for group in S10 M10 C12 I10 W14 T12 A18 K10 V07; do
    prefix=${group%??}
    upper=${group#?}
    for n in $(seq 1 "$((${upper#0}))"); do
      case_id=$(printf '%s%02d' "$prefix" "$n")
      case "$case_id" in K0[1467]|V0[1-6]) continue ;; esac
      if [ -n "${ACQUISITION_CASE:-}" ] && [ "$ACQUISITION_CASE" != "$case_id" ]; then continue; fi
      printf '%s\n' "$case_id"
    done
  done | xargs -n 1 -P 3 sh -ec '
    case_id=$1
    output="$EVIDENCE_DIR/device/acquisition/$case_id"
    echo "独立采集场景 $case_id"
    mkdir -p "$output"
    EVIDENCE_DIR="$output" ACQUISITION_CASE="$case_id" sh tools/test/isolated.sh device-acquisition >"$output.log" 2>&1 || {
      tail -40 "$output.log"
      echo "采集场景 $case_id 请检查 $output.log"
      exit 1
    }
    grep -E "$case_id sample .*verified requests" "$output.log"
  ' sh
}
case "$1" in
  test-integration)
    docker volume create "$GO_MOD_VOLUME" >/dev/null
    docker volume create "$GO_BUILD_VOLUME" >/dev/null
    scenario integration
    if [ -n "${ACQUISITION_CASE:-}" ]; then exit 0; fi ;;
  test-contract)
    image browser
    if [ -n "${ACQUISITION_CASE:-}" ] && [ "${2:-}" != --reuse ]; then
      if [ "$ACQUISITION_CASE" = V06 ]; then scenario device-api; exit 0; fi
      acquisition_cases
      test -s "$EVIDENCE_DIR/device/acquisition/$ACQUISITION_CASE/case.json"
      exit 0
    fi
    unset ACQUISITION_CASE
    for group in contract security boundaries rbac device-api; do scenario "$group"; done
    acquisition_cases
    ;;
  test-e2e)
    image browser
    if [ -n "${ACQUISITION_CASE:-}" ]; then
      case "$ACQUISITION_CASE" in V0[2345]|K09) ;; *) fail '浏览器单例请选择 V02 到 V05 或 K09' ;; esac
      for engine in chromium webkit; do scenario "device-acquisition-$engine"; done
      exit 0
    fi
    for engine in chromium webkit; do
      for suite in "$engine" "rbac-$engine" "layout-$engine" "device-$engine" "device-acquisition-$engine"; do scenario "$suite"; done
    done
    if [ "${2:-}" != --reuse ]; then scenario operations; sh tests/operations/dev-isolation.sh; fi ;;
  test-performance)
    if [ -n "${ACQUISITION_CASE:-}" ]; then
      case "$ACQUISITION_CASE" in V08|V09) ;; *) fail '负载单例请选择 V08 或 V09' ;; esac
      scenario device-acquisition-load
      exit 0
    fi
    for suite in performance authorization device-performance device-acquisition-load; do scenario "$suite"; done ;;
  operations) scenario operations; sh tests/operations/dev-isolation.sh ;;
  release) scenario release ;;
  *) exit 2 ;;
esac

case "$1" in
  test-integration|test-contract|test-e2e|test-performance)
    docker run --rm --network none -v "$PWD:/tree:ro" -v "$EVIDENCE_DIR:/out:ro" \
      python:3.13-alpine python -B /tree/tools/test/report.py "${1#test-}" ;;
esac
