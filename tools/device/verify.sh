#!/bin/sh
# Verify a physical device-only tree. A and B enter only the coexistence test.
set -eu
root=${EVIDENCE_DIR:?}
for runner in tools/device/*.sh;do sh -n "$runner";done
for side in web server;do mv "$side/tests/fixtures" "$root/$side-fixtures";done
step(){
 name=$1
 shift
 echo "[$(date -u +%FT%TZ)] START device-$name"
 start=$(date +%s)
 export EVIDENCE_DIR="$root/$name"
 mkdir "$EVIDENCE_DIR"
 log="$root/$name.log"
 "$@" >"$log" 2>&1 || { tail -40 "$log";echo "FAIL device-$name";exit 1; }
 if grep -E -- '--- SKIP:|[1-9][0-9]* (skipped|todo|pending)|\[skipped\]' "$log" >/dev/null;then echo "FAIL skipped tests";exit 1;fi
 grep -E '^(ok[[:space:]]|[UVABEGC][0-9][0-9] |Browser suite |\{"load")' "$log" | tail -16 || :
 echo "PASS device-$name exit=0 duration=$(($(date +%s)-start))s"
}
# Diff the checked-in generated code before generating so drift cannot be repaired silently.
for name in check-generated generate lint typecheck test;do step "$name" make "$name";done
grep -q '^--- PASS: TestDeviceRPCs ' "$root/test.log"
test "$(grep -c 'PASS: TestDeviceRPCs/D' "$root/test.log")" -eq 40
step integration sh tools/device/integration.sh
step dev sh tools/device/development.sh
step api sh tools/device/api.sh
check_evidence(){
 docker run --rm --network none -v "$PWD/tools/device:/tools:ro" -v "$root:/evidence:ro" python:3.13-alpine python -B /tools/evidence.py /evidence "$@"
}
check_evidence api
for engine in chromium webkit;do
 step "$engine" sh tools/device/browser.sh "$engine" reuse
done
step performance sh tools/device/performance.sh reuse
test "$(wc -l <"$root/performance/v09.ndjson")" -eq 3
for side in web server;do mv "$root/$side-fixtures" "$side/tests/fixtures";done
step coexistence sh tools/device/mixed.sh reuse
check_evidence
echo 'PASS device 40 RPCs, mixed assembly, PostgreSQL, Redis, TLS, Chromium, WebKit and 3 load rounds'
