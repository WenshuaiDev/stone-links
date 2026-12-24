# Sourced by the isolated system test driver.
if [ "${ACQUISITION_BROWSER:-}" = 1 ]; then
  # Each case owns a disposable project, isolated sessions, and its own sample.
  root="$EVIDENCE_DIR"
  for id in ${ACQUISITION_CASE:-V02 V03 V04 V05 K09}; do
    case "$id" in
      V02|V03) level=机 ;;
      V04|V05|K09) level=站 ;;
      *) echo "未知采集浏览器用例 $id"; exit 2 ;;
    esac
    (
      export EVIDENCE_DIR="$root/$id"
      mkdir -p "$EVIDENCE_DIR"
      start_test_environment "acq-$1-$(printf '%s' "$id" | tr '[:upper:]' '[:lower:]')"
      device_up
      harness node /checks/contract/device/acquisition-seed.mjs browser "$level" 配甲 维甲 维全 读甲
      if [ "$id" = K09 ]; then
        device_browser "$1" acquisition.spec.ts --grep "采集验收 K09 · 断开"
        compose restart server
        ready
        device_browser "$1" acquisition.spec.ts --grep "采集验收 K09 · 重启"
      else
        device_browser "$1" acquisition.spec.ts --grep "采集验收 $id "
      fi
      logs
    )
    for file in browser-results.ndjson browser-steps.ndjson acquisition-browser.ndjson acquisition-requests.ndjson service.log; do
      cat "$root/$id/$file" >> "$root/$file"
    done
  done
  return 0
fi
device_up
harness node /checks/contract/device/cases.mjs seed
device_browser "$1" walkthrough.spec.ts
docker run --rm --network none -v "$PWD/tests/fixtures/device:/tools:ro" -v "$EVIDENCE_DIR:/evidence:ro" python:3.13-alpine python -B /tools/xlsx.py browser
harness node /checks/contract/device/cases.mjs matrix
device_browser "$1" --grep-invert '性能|W07过期|V05现场|采集验收'
harness node /checks/contract/device/cases.mjs visibility
device_browser "$1" sources.spec.ts
logs
mv "$EVIDENCE_DIR/service.log" "$EVIDENCE_DIR/application.log"
export SESSION_IDLE=8s
compose up -d --no-build --force-recreate server web
ready
device_browser "$1" --grep W07过期
logs
