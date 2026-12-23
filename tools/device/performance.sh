#!/bin/sh
. ./tools/device/setup.sh
if [ "${1:-}" != reuse ];then build_device;fi
docker info --format 'CPU={{.NCPU}} memory={{.MemTotal}}' | tee "$EVIDENCE_DIR/host.txt"
device_up
harness node /checks/device/load.mjs prepare
if [ "${2:-}" != batches ];then
 harness node /checks/device/load.mjs measure
fi
id=$(compose ps -q server)
(
 while [ ! -e "$EVIDENCE_DIR/finished" ];do
   printf '%s ' "$(date -u +%FT%TZ)"
   docker stats --no-stream --format '{{.MemUsage}} {{.CPUPerc}}' "$id" || exit 0
 done
) >"$EVIDENCE_DIR/memory.txt" &
monitor=$!
export STONE_LOAD=idle
device_browser chromium --grep 性能
harness node /checks/device/load.mjs busy >"$EVIDENCE_DIR/busy.log" 2>&1 &
concurrent=$!
for i in $(seq 1 60);do [ ! -e "$EVIDENCE_DIR/started" ] || break;sleep 1;done
test -s "$EVIDENCE_DIR/started"
export STONE_LOAD=busy
device_browser chromium --grep 性能
touch "$EVIDENCE_DIR/finished"
wait "$monitor"
unset monitor
wait "$concurrent"
cat "$EVIDENCE_DIR/busy.log"
cat "$EVIDENCE_DIR/device-performance.ndjson"
test "$(wc -l < "$EVIDENCE_DIR/device-performance.ndjson")" -eq 6
test -s "$EVIDENCE_DIR/memory.txt"
harness node /checks/device/exports.mjs limits
docker run --rm --network none -v "$PWD/tools/device:/tools:ro" -v "$EVIDENCE_DIR:/evidence:ro" python:3.13-alpine python -B /tools/xlsx.py scale
harness node /checks/device/exports.mjs interruptions >"$EVIDENCE_DIR/interruptions.log" 2>&1 &
job=$!
for i in $(seq 1 90);do [ ! -e "$EVIDENCE_DIR/restart" ] || break;kill -0 "$job" 2>/dev/null || break;sleep 1;done
if [ ! -s "$EVIDENCE_DIR/restart" ];then cat "$EVIDENCE_DIR/interruptions.log";exit 1;fi
compose kill -s SIGKILL server
touch "$EVIDENCE_DIR/killed"
compose up -d --no-build server
ready
touch "$EVIDENCE_DIR/restarted"
wait "$job" || { cat "$EVIDENCE_DIR/interruptions.log";exit 1; }
cat "$EVIDENCE_DIR/interruptions.log"
logs
