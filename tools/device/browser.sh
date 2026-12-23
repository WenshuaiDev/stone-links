#!/bin/sh
. ./tools/device/setup.sh
if [ "${2:-}" != reuse ];then build_device;fi
device_up
harness node /checks/device/cases.mjs seed
device_browser "$1" --grep-invert '性能|W07过期'
logs
mv "$EVIDENCE_DIR/service.log" "$EVIDENCE_DIR/application.log"
export SESSION_IDLE=8s
compose up -d --no-build --force-recreate server web
ready
device_browser "$1" --grep W07过期
logs
