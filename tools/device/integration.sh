#!/bin/sh
. ./tools/device/setup.sh
export INTEGRATION_INSTANCE="$PROJECT"
init_volumes
compose up -d --wait --wait-timeout 90 postgres redis
sql -c "CREATE SCHEMA verification; CREATE TABLE verification.instance(id int PRIMARY KEY CHECK(id=1),instance text NOT NULL); INSERT INTO verification.instance VALUES(1,'$PROJECT')"
compose exec -T redis redis-cli SET verification:instance "$PROJECT" EX 1800 | grep -qx OK
compose run --no-deps -T --rm --entrypoint sh integration -ec 'export INTEGRATION_DSN="$(cat /fixture/database_url)"; exec go test -mod=readonly -count=1 -v -timeout 15m -tags integration,deviceintegration -run "^TestDevice" ./tests/integration' >"$EVIDENCE_DIR/device-go.log" 2>&1 || { tail -50 "$EVIDENCE_DIR/device-go.log";exit 1; }
grep -E '^--- PASS: TestDevice' "$EVIDENCE_DIR/device-go.log"
grep -q '^--- PASS: TestDevicePolicy' "$EVIDENCE_DIR/device-go.log"
grep -q '^--- PASS: TestDeviceCore' "$EVIDENCE_DIR/device-go.log"
if grep -q '^--- SKIP:' "$EVIDENCE_DIR/device-go.log";then exit 1;fi
