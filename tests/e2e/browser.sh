# Sourced by the isolated system test driver.
device_up
harness node /checks/contract/device/cases.mjs seed
device_browser "$1" --grep-invert '性能|W07过期'
logs
mv "$EVIDENCE_DIR/service.log" "$EVIDENCE_DIR/application.log"
export SESSION_IDLE=8s
compose up -d --no-build --force-recreate server web
ready
device_browser "$1" --grep W07过期
logs
