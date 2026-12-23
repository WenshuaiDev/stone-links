# Sourced by the isolated system test driver.
device_up
harness node /checks/contract/device/cases.mjs seed
device_browser "$1" walkthrough.spec.ts
docker run --rm --network none -v "$PWD/tests/fixtures/device:/tools:ro" -v "$EVIDENCE_DIR:/evidence:ro" python:3.13-alpine python -B /tools/xlsx.py browser
harness node /checks/contract/device/cases.mjs matrix
device_browser "$1" --grep-invert '性能|W07过期|V05现场'
harness node /checks/contract/device/cases.mjs visibility
device_browser "$1" sources.spec.ts
logs
mv "$EVIDENCE_DIR/service.log" "$EVIDENCE_DIR/application.log"
export SESSION_IDLE=8s
compose up -d --no-build --force-recreate server web
ready
device_browser "$1" --grep W07过期
logs
