# Each invocation runs in a fresh project owned by tools/test/isolated.sh.
case_id=${ACQUISITION_CASE:?}
case "$case_id" in
  [SMCIWTAK][01][0-9]|V07) ;;
  *) exit 2 ;;
esac
# Each scenario needs a migrated empty database. The original device API
# suite exercises the two repeated synchronizations and both workbook sets.
database_up
compose up -d --no-build server web
ready
bootstrap_fixture
if [ "$case_id" = T12 ]; then
  docker run --rm --network none -v "${PROJECT}_fixtures:/fixture" -v "$PWD/tests/fixtures/device:/tools:ro" python:3.13-alpine python -B /tools/xlsx.py create
fi
typed_case() {
  compose run --rm -T --no-deps -v "$EVIDENCE_DIR:/evidence" \
    -e ACQUISITION_SOURCE_KEYS -e "ACQUISITION_CASE=$case_id" -e "ACQUISITION_PHASE=${1:-}" \
    -v "$PWD/tests/contract/device/typed.test.mjs:/workspace/web/typed.test.mjs:ro" harness pnpm exec vitest run typed.test.mjs
}
printf '%s\n' "$PROJECT" >"$EVIDENCE_DIR/project.txt"
await_case() {
  for tick in $(seq 1 900); do
    if [ -s "$EVIDENCE_DIR/$1" ]; then return; fi
    kill -0 "$job" 2>/dev/null || return 1
    sleep 1
  done
  return 1
}
case "$case_id" in
  A18|K09)
    typed_case &
    job=$!
    if [ "$case_id" = A18 ]; then
      await_case transfer-ready
      prior=$(sed -n '1p' "$EVIDENCE_DIR/transfer-ready")
      successor=$(sed -n '2p' "$EVIDENCE_DIR/transfer-ready")
      { printf '%s\n' "$STONE_ENV" "$prior" "$successor" "$successor" 'A18 设备权限交接'; bootstrap_password; } |
        DEPLOY_FILE=/dev/null DEPLOY_PROJECT="$PROJECT" ./stone transfer admin
      touch "$EVIDENCE_DIR/transfer-done"
    else
      await_case committed
      compose restart server
      ready
      touch "$EVIDENCE_DIR/restarted"
      await_case pending
      compose exec -T redis sh -ec 'redis-cli --scan --pattern "device:acquisition:*" | xargs -r redis-cli del >/dev/null'
      touch "$EVIDENCE_DIR/removed"
    fi
    wait "$job" ;;
  K10)
    typed_case backup
    DEPLOY_FILE=/dev/null DEPLOY_PROJECT="$PROJECT" ./stone cleanup
    source_project=$PROJECT
    # In-memory cross-database negative control only. The ticket is never
    # persisted in the report, only a digest is retained by the harness.
    ACQUISITION_SOURCE_KEYS=$(compose exec -T redis redis-cli --scan --pattern 'device:acquisition:*')
    export ACQUISITION_SOURCE_KEYS
    (
      start_test_environment device-acquisition-recovery
      storage_up
      printf '%s\n' "$PROJECT" >"$EVIDENCE_DIR/restore-project.txt"
      docker run --rm --network none -v "${source_project}_fixtures:/source:ro" -v "${PROJECT}_fixtures:/fixture" golang:1.25.5-bookworm cp /source/admin /fixture/admin
      (PROJECT=$source_project; compose exec -T postgres pg_dump -Fc -U postgres stone_test) |
        compose exec -T postgres pg_restore --exit-on-error -U postgres -d stone_test
      compose up -d --no-build server web
      ready
      typed_case restore
    ) ;;
  *) typed_case ;;
esac
test -s "$EVIDENCE_DIR/case.json"
if grep -q "\"$case_id\":" tests/contract/device/acquisition-pages.json; then
  compose run --rm --no-deps -T -v "$EVIDENCE_DIR:/evidence" \
    -v "$PWD/tests/contract/device/acquisition-page.mjs:/workspace/web/acquisition-page.mjs:ro" browser node acquisition-page.mjs
fi
logs
