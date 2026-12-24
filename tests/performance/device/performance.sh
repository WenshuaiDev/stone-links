docker info --format 'CPU={{.NCPU}} memory={{.MemTotal}}' | tee "$EVIDENCE_DIR/host.txt"
# Sourced by the isolated system test driver.
device_up
if [ "${ACQUISITION_LOAD:-}" = 1 ]; then
  docker version --format '{{.Server.Version}} {{.Server.Os}} {{.Server.Arch}}' >> "$EVIDENCE_DIR/host.txt"
  docker inspect --format '{{.Config.Image}} {{.HostConfig.NanoCpus}} {{.HostConfig.Memory}}' "$(compose ps -q server)" >> "$EVIDENCE_DIR/host.txt"
  harness node /checks/performance/device/acquisition.mjs "${ACQUISITION_CASE:-all}"
  logs
  exit 0
fi
harness node /checks/performance/device/load.mjs prepare
harness node /checks/performance/device/load.mjs measure
id=$(compose ps -q server)
(
 while [ ! -e "$EVIDENCE_DIR/finished" ];do
   printf '%s ' "$(date -u +%FT%TZ)"
   docker stats --no-stream --format '{{.MemUsage}} {{.CPUPerc}}' "$id" || exit 0
 done
) >"$EVIDENCE_DIR/memory.txt" &
monitor=$!
export STONE_LOAD=idle
harness node /checks/performance/device/load.mjs write "$STONE_LOAD"
device_browser chromium --grep 性能
harness node /checks/performance/device/load.mjs busy >"$EVIDENCE_DIR/busy.log" 2>&1 &
concurrent=$!
for i in $(seq 1 60);do [ ! -e "$EVIDENCE_DIR/started" ] || break;sleep 1;done
test -s "$EVIDENCE_DIR/started"
export STONE_LOAD=busy
harness node /checks/performance/device/load.mjs write "$STONE_LOAD"
device_browser chromium --grep 性能
touch "$EVIDENCE_DIR/finished"
wait "$monitor"
unset monitor
wait "$concurrent"
. ./tests/performance/device/material.sh
cat "$EVIDENCE_DIR/busy.log"
cat "$EVIDENCE_DIR/device-performance.ndjson"
test "$(wc -l < "$EVIDENCE_DIR/device-performance.ndjson")" -eq 6
test -s "$EVIDENCE_DIR/memory.txt"
harness node /checks/contract/device/exports.mjs limits
docker run --rm --network none -v "$PWD/tests/fixtures/device:/tools:ro" -v "$EVIDENCE_DIR:/evidence:ro" python:3.13-alpine python -B /tools/xlsx.py scale
harness node /checks/contract/device/exports.mjs revocation >"$EVIDENCE_DIR/interruptions.log" 2>&1 || { cat "$EVIDENCE_DIR/interruptions.log"; exit 1; }
harness node /checks/contract/device/exports.mjs interruptions >>"$EVIDENCE_DIR/interruptions.log" 2>&1 &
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
