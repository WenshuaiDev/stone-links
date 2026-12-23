#!/bin/sh
. ./tools/device/setup.sh
if [ "${1:-}" != reuse ];then build_device;fi
device_up
compose run --rm -T --no-deps -v "$EVIDENCE_DIR:/evidence" \
 -v "$PWD/tools/device/typed.test.mjs:/workspace/web/typed.test.mjs:ro" harness pnpm exec vitest run typed.test.mjs
harness pnpm exec vitest run tests/device/client.test.ts
docker run --rm --network none -v "$PWD/tools/device:/tools:ro" -v "$EVIDENCE_DIR:/evidence:ro" python:3.13-alpine python -B /tools/xlsx.py read
logs
mv "$EVIDENCE_DIR/service.log" "$EVIDENCE_DIR/application.log"
export SESSION_IDLE=8s
compose up -d --no-build --force-recreate server web
ready
harness node /checks/device/exports.mjs idle
logs
