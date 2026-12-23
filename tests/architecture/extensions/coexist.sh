#!/bin/sh
# Simulate a retirement and reinstallation in the A+B sandbox only.
set -eu
. ./tools/test/environment.sh
. ./tests/support/device.sh
. ./tests/architecture/extensions/build.sh
base_tag=${STONE_TAG:?}
mkdir "${EVIDENCE_DIR:?}"
export IP_LIMIT=2000 FAILURE_LIMIT=200
start_test_environment coexist
device_up
harness node /checks/contract/device/cases.mjs coexist
compose stop server web
prepare_providers
for unit in assembly a b; do
  sql < "server/tests/fixtures/$unit/migration.sql"
done

for selection in both retired; do
  export STONE_TAG="$base_tag-coexist-$selection"
  work="$EVIDENCE_DIR/build-$selection"
  mkdir "$work"
  stage_inputs "$work" "$selection"
  build_fixtures "$work" "$selection"
  rm -rf "$work"
done

for phase in installed removed reinstalled; do
  retire=""
  if [ "$phase" = removed ]; then
    export STONE_TAG="$base_tag-coexist-retired"
    if sync_catalog; then echo 'unexpected automatic retirement'; exit 1; fi
    retire=device
  else
    export STONE_TAG="$base_tag-coexist-both"
  fi
  (RETIRE_MODULES="$retire"; sync_catalog)
  compose up -d --no-build --force-recreate server web
  ready
  harness node /checks/architecture/extensions/coexist.mjs "$phase"
  compose run --rm --no-deps -T -v "$EVIDENCE_DIR:/evidence" -e EXTENSION_PHASE="$phase" \
    browser pnpm exec playwright test -c tests/fixtures/playwright.fixtures.config.ts --project=chromium
  grep -q "V03 · $phase" "$EVIDENCE_DIR/browser-results.ndjson"
  sql -c "select code,status,definition_version from permissions where module!='device' order by code" >"$EVIDENCE_DIR/$phase.txt"
  cmp "$EVIDENCE_DIR/installed.txt" "$EVIDENCE_DIR/$phase.txt"
  compose stop server web
done
logs
echo 'PASS V03 coexistence, retirement and reinstallation'
