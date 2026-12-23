#!/bin/sh
set -eu
# Explicit inputs. Compose never imports the developer's .env in verification.
case "$1" in
 build) export STONE_ENTRY=${STONE_ENTRY:-main} ;;
 *) unset STONE_ENTRY ;;
esac
unset RETIRE_MODULES RETIRE_ROLES
unset COMPOSE_FILE COMPOSE_PROFILES COMPOSE_PROJECT_NAME WEB_PORT LOCAL_HTTP LOG_LEVEL TRUSTED_PROXY
unset VITE_SITE_NAME VITE_SITE_TITLE VITE_SITE_ICON VITE_SITE_BACKGROUND VITE_SITE_PRIMARY
unset DEPLOY_FILE DEPLOY_PROJECT SITE_ID COOKIE_NAME
unset SESSION_IDLE SESSION_ABSOLUTE TOKEN_TTL HASH_CONCURRENCY HASH_WAIT IP_WINDOW IP_LIMIT FAILURE_WINDOW FAILURE_LIMIT
unset DB_POOL REDIS_POOL REDIS_TIMEOUT DB_LOCK_TIMEOUT API_TIMEOUT
export STONE_ENV=verify STONE_DB=stone_test SITE_ORIGIN=https://web
export STONE_TAG=${STONE_TAG:-verify-$(date +%s)-$$}
export GO_MOD_VOLUME=${GO_MOD_VOLUME:-stoneauth-go-mod}
export GO_BUILD_VOLUME=${GO_BUILD_VOLUME:-stoneauth-go-build}
if [ -z "${EVIDENCE_DIR:-}" ]; then
  base=${TMPDIR:-/tmp}
  if [ -d "$HOME/Work/Runtime/scratch" ]; then base=$HOME/Work/Runtime/scratch; fi
  EVIDENCE_DIR=$(mktemp -d "$base/$(date +%F)-stone-verify.XXXXXXXX")
  if [ "$1" != verify ] && [ "${1#verify-}" = "$1" ]; then trap 'rm -rf "$EVIDENCE_DIR"' EXIT; fi
fi
mkdir -p "$EVIDENCE_DIR"
export EVIDENCE_DIR
case "$1" in
  verify)
    echo "Verification evidence  $EVIDENCE_DIR"
    verify_mode(){
      mode=$1
      started=$(date +%s)
      echo "[$(date -u +%FT%TZ)] START verify-$mode"
      sh tools/verify-inputs.sh "$mode" > "$EVIDENCE_DIR/$mode.log" 2>&1 || {
        tail -60 "$EVIDENCE_DIR/$mode.log";echo "FAIL verify-$mode";exit 1
      }
      grep -E '^(PASS |protected |OP01 |P0|F[0-5] |D0|ok[[:space:]])' "$EVIDENCE_DIR/$mode.log" || :
      grep -q "^PASS verify-$mode" "$EVIDENCE_DIR/$mode.log" || exit 1
      echo "verified $mode exit=0 duration=$(($(date +%s)-started))s"
      if [ "$mode" != base ] && [ "$mode" != device ];then cmp "$EVIDENCE_DIR/base/frozen.json" "$EVIDENCE_DIR/$mode/frozen.json";fi
    }
    baseline(){
      for mode in base extensions release;do verify_mode "$mode";done
      if [ -d api/device ];then
        EVIDENCE_DIR="$EVIDENCE_DIR/third-role" sh tools/acceptance.sh identity.audit_reader
      fi
    }
    if [ -d api/device ] && [ "${VERIFY_DEVICE_PARALLEL:-0}" = 1 ];then
      # Both paths use separate freezes, tags, databases and evidence roots.
      # Wait for both so an early error cannot orphan the other test stack.
      verify_mode device &
      optional=$!
      baseline &
      standard=$!
      result=0
      wait "$standard" || result=1
      wait "$optional" || result=1
      test "$result" = 0
    else
      baseline
      if [ -d api/device ];then verify_mode device;fi
    fi
    if [ -d api/device ];then
      echo 'PASS verify 4/4 and third-role'
    else
      echo 'PASS verify 3/3'
    fi
    exit 0 ;;
  verify-base|verify-extensions|verify-release|verify-device)
    echo "Verification evidence  $EVIDENCE_DIR"
    exec sh tools/verify-inputs.sh "${1#verify-}" ;;
esac
if [ "$1" = base-suite ]; then
  echo "Verification evidence  $EVIDENCE_DIR"
  docker version --format '{{.Server.Version}} {{.Server.Os}} {{.Server.Arch}}'
  docker compose version
  docker info --format 'CPU={{.NCPU}} memory={{.MemTotal}}'
  [ "$(docker info --format '{{.NCPU}}')" -ge 4 ] || { echo "requires 4 CPUs"; exit 1; }
  start=$(date +%s)
  reuse=false
  for part in check-generated lint typecheck test test-integration test-contract build test-e2e test-performance; do
    echo "[$(date -u +%FT%TZ)] START $part"
    began=$(date +%s)
    log="$EVIDENCE_DIR/$part.log"
    sh tools/check.sh "$part" "$reuse" > "$log" 2>&1 || {
      tail -60 "$log"; echo "FAIL $part"; exit 1
    }
    if grep -E -- '--- SKIP:|[1-9][0-9]* (skipped|todo|pending)|\[skipped\]' "$log" >/dev/null; then
      echo "FAIL skipped tests in $part";exit 1
    fi
    case "$part" in
      test|test-contract)
        grep -E 'Tests .*[1-9][0-9]* passed' "$log" >/dev/null || { echo "FAIL no Vitest tests in $part"; exit 1; }
        if [ "$part" = test ]; then
          grep -q '^--- PASS: Test' "$log" || { echo 'FAIL no Go tests'; exit 1; }
        fi ;;
      build) reuse=true ;;
    esac
    case "$part" in
      test-contract) suites="contract security boundaries rbac" ;;
      test-e2e) suites="chromium webkit rbac-chromium rbac-webkit layout-chromium layout-webkit operations" ;;
      test-performance) suites="performance authorization" ;;
      *) suites="" ;;
    esac
    for suite in $suites;do
      if ! test -s "$EVIDENCE_DIR/$suite/audit.txt" || ! test -s "$EVIDENCE_DIR/$suite/service.log" ||
         ! grep -q "^S08 $suite service and proxy log checks passed" "$log"; then
        echo "FAIL incomplete audit or log checks for $suite";exit 1
      fi
    done
    grep -E '^(ok[[:space:]]|Tests |.{0,12}Tests  |Browser suite|\{"label"|G0[0-9] |F0[0-9] |X01 |S0[0-9]|U16 |A0[0-9] |\[chromium\]|\[webkit\])' "$log" | tail -28 || :
    echo "PASS $part exit=0 duration=$(($(date +%s)-began))s"
  done
  echo "PASS base-suite 9/9 duration=$(($(date +%s)-start))s"
  exit 0
fi
. ./tools/stack.sh
go_image=golang:1.25.5-bookworm
go_checks(){
  docker run --rm -v "$PWD/server:/workspace/server:ro" -v "$GO_MOD_VOLUME:/go/pkg/mod" \
    -v "$GO_BUILD_VOLUME:/root/.cache/go-build" -w /workspace/server "$go_image" "$@"
}
generator(){
  docker build -q -t "stone-gen:$STONE_TAG" -f deploy/generator.Dockerfile .
  mounted=ro
  if [ "$1" = generate ]; then mounted=rw;fi
  if [ -n "${GEN_FIXTURE:-}" ]; then
    case "$GEN_FIXTURE" in a|b) ;; *) exit 2;; esac
    docker run --rm -v "$PWD/server/tests/fixtures/$GEN_FIXTURE:/workspace:$mounted" -v stoneauth-buf:/root/.cache/buf "stone-gen:$STONE_TAG" sh -ec '
      if [ "$1" = generate ];then buf format -w api;buf lint;buf generate --clean
      else buf lint;buf generate -o /tmp/out;diff -ru gen /tmp/out/gen;diff -ru schema /tmp/out/schema;fi' fixture "$1"
    return
  fi
  docker run --rm -v "$PWD:/workspace:$mounted" -v stoneauth-buf:/root/.cache/buf "stone-gen:$STONE_TAG" sh /workspace/tools/generate.sh "$1"
}
frontend_tools(){
  docker build -q -t "stone-links-tools:$STONE_TAG" --target tools -f deploy/web.Dockerfile .
}
frontend(){
  frontend_tools
  docker run --rm -v "$PWD/web/src:/workspace/web/src:ro" -v "$PWD/web/tests:/workspace/web/tests:ro" \
    -v "$PWD/web/tsconfig.json:/workspace/web/tsconfig.json:ro" -v "$PWD/web/vite.config.ts:/workspace/web/vite.config.ts:ro" \
    -v "$PWD/web/playwright.config.ts:/workspace/web/playwright.config.ts:ro" "stone-links-tools:$STONE_TAG" pnpm run "$1"
}
build_server(){
  docker build -q "$@" --build-arg "STONE_ENTRY=${STONE_ENTRY:-main}" --build-arg "STONE_VERSION=$STONE_TAG" -t "stone-links-server:$STONE_TAG" -f deploy/server.Dockerfile .
}
production(){
  build_server "$@"
  docker build -q "$@" --build-arg "STONE_ENTRY=${STONE_ENTRY:-main}" -t "stone-links-web:$STONE_TAG" -f deploy/web.Dockerfile .
}
browser_image(){
  docker build -q -t "stone-links-browser:$STONE_TAG" -f deploy/browser.Dockerfile .
}
run_isolated(){
  sh tools/isolated.sh "$1"
}

case "$1" in
  generate) generator generate ;;
  check-generated) generator check; generator negative ;;
  lint)
    docker build -q -t "stone-gen:$STONE_TAG" -f deploy/generator.Dockerfile .
    docker run --rm -v "$PWD:/workspace:ro" -v stoneauth-buf:/root/.cache/buf "stone-gen:$STONE_TAG" buf lint
    go_checks sh -ec 'out=$(gofmt -l cmd internal migrations tests); if [ -n "$out" ];then echo "$out";exit 1;fi; go vet -mod=readonly ./... && go vet -mod=readonly -tags integration ./...'
    frontend lint ;;
  typecheck) frontend typecheck ;;
  test)
    go_checks go test -mod=readonly -race -count=1 -v ./...
    frontend test ;;
  test-integration)
    docker volume create "$GO_MOD_VOLUME" >/dev/null
    docker volume create "$GO_BUILD_VOLUME" >/dev/null
    build_server
    run_isolated integration ;;
  test-contract)
    frontend_tools
    production
    run_isolated contract
    run_isolated security
    run_isolated boundaries
    run_isolated rbac ;;
  test-e2e)
    frontend_tools
    if [ "${2:-false}" != true ]; then production; fi
    browser_image
    run_isolated chromium
    run_isolated webkit
    run_isolated rbac-chromium
    run_isolated rbac-webkit
    # Keep the first-screen sample independent of earlier writes and login rate counters.
    run_isolated layout-chromium
    run_isolated layout-webkit
    run_isolated operations
    sh tools/dev-isolation.sh ;;
  test-performance)
    frontend_tools
    if [ "${2:-false}" != true ]; then production; fi
    run_isolated performance
    run_isolated authorization ;;
  build)
    echo 'F02 cold production build --no-cache'
    production --no-cache
    docker run --rm --network none --entrypoint /stone "stone-links-server:$STONE_TAG" help | grep -F 'create admin'
    docker run --rm --network none --entrypoint /stone "stone-links-server:$STONE_TAG" version | grep -F -- "$STONE_TAG"
    for component in stone-links-server stone-links-web;do
      docker image inspect -f '{{.Id}} {{.Architecture}} {{.Size}}' "$component:$STONE_TAG"
      if docker history --no-trunc --format '{{.CreatedBy}}' "$component:$STONE_TAG" | grep -qiE 'openapi|swagger|postgres://[^ ]+@|BEGIN .*PRIVATE KEY'; then
        echo "unsafe layer $component"; exit 1
      fi
    done
    if find api server web/src deploy -iname '*openapi*' -o -iname '*swagger*' | grep -q .;then exit 1;fi ;;
  *) echo "unknown stage";exit 2 ;;
esac
