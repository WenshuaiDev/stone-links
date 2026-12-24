#!/bin/sh
# Each scenario runs in a separate process. An EXIT trap owns exactly one project.
set -eu
. ./tools/test/environment.sh
mkdir -p "$EVIDENCE_DIR"
start_test_environment "$1"
case "$1" in
  integration)
    # TestMain migrates an empty database; the identity and device suites also
    # provision private schemas to exercise their respective migration paths.
    storage_up
    sql -c "CREATE SCHEMA verification; CREATE TABLE verification.instance(id int PRIMARY KEY CHECK(id=1),instance text NOT NULL); INSERT INTO verification.instance VALUES(1,'$PROJECT')"
    compose exec -T redis redis-cli SET verification:instance "$PROJECT" EX 1800 | grep -qx OK
    if [ -n "${ACQUISITION_CASE:-}" ]; then
      case "$ACQUISITION_CASE" in
        K0[1-8]|T11) suffix=$ACQUISITION_CASE ;;
        V01|K10) suffix=V01K10 ;;
        A07|A13) suffix=A07A13 ;;
        F47) suffix=F47 ;;
        *) echo '无对应采集集成用例'; exit 2 ;;
      esac
      selector="TestDeviceAcquisition$suffix"
      compose run --no-deps -T --rm -e "GOFLAGS=-run=^$selector$" integration >"$EVIDENCE_DIR/go.log" 2>&1 || { tail -50 "$EVIDENCE_DIR/go.log"; exit 1; }
      grep "^--- PASS: $selector " "$EVIDENCE_DIR/go.log"
      exit 0
    fi
    compose run --no-deps -T --rm integration > "$EVIDENCE_DIR/go.log" 2>&1 || { tail -50 "$EVIDENCE_DIR/go.log"; exit 1; }
    for prefix in TestX TestDevicePolicy TestDeviceCore; do
      grep -q "^--- PASS: $prefix" "$EVIDENCE_DIR/go.log"
    done
    if grep -q '^--- SKIP:' "$EVIDENCE_DIR/go.log"; then exit 1; fi
    grep -E '^--- PASS:|^ok[[:space:]]' "$EVIDENCE_DIR/go.log"
    exit 0 ;;
  device-*)
    export IP_LIMIT=2000 FAILURE_LIMIT=200 SESSION_IDLE=30m SESSION_ABSOLUTE=8h
    . ./tests/support/device.sh
    set -- "${1#device-}"
    case "$1" in
      api) . ./tests/contract/device/api.sh ;;
      acquisition) . ./tests/contract/device/acquisition.sh ;;
      acquisition-load) export ACQUISITION_LOAD=1; . ./tests/performance/device/performance.sh ;;
      acquisition-chromium|acquisition-webkit) export ACQUISITION_BROWSER=1; set -- "${1#acquisition-}" acquisition; . ./tests/e2e/browser.sh ;;
      chromium|webkit) . ./tests/e2e/browser.sh ;;
      performance) . ./tests/performance/device/performance.sh ;;
      *) exit 2 ;;
    esac
    exit 0 ;;
esac

database_up
case "$1" in
  operations) . ./tests/operations/operations.sh ;;
  release) . ./tests/release/live.sh ;;
  *)
    compose up -d --no-build server web
    ready
    bootstrap_fixture
    case "$1" in
      contract) harness pnpm run test:contract ;;
      security|boundaries|rbac) harness node "/checks/contract/identity/$1.mjs" ;;
      chromium|webkit|rbac-chromium|rbac-webkit|layout-chromium|layout-webkit)
        . ./tests/e2e/identity.sh ;;
      performance|authorization) . ./tests/performance/identity/run.sh ;;
      *) exit 2 ;;
    esac ;;
esac
sql -F '|' -c "select request_id, client_request_id, action, result, reason, occurred_at, change_summary->>'versionBefore', change_summary->>'versionAfter',actor_id,target_id from audit_logs order by occurred_at" > "$EVIDENCE_DIR/audit.txt"
check_service_logs
echo "S08 $1 service and proxy log checks passed"
