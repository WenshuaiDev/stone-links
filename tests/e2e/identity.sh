# Validate independent browser results and verify restart invariants.
engine=${1##*-}
browser_suite(){
  compose run --rm --no-deps -T -v "$EVIDENCE_DIR:/evidence" browser pnpm run test:e2e "--project=$engine" "$@"
}
case "$1" in
  layout-*)
    browser_suite responsive.spec.ts
    test "$(wc -l < "$EVIDENCE_DIR/layout.ndjson")" -ge 96
    grep -q '"title":"布局 · 窄屏导航' "$EVIDENCE_DIR/browser-results.ndjson"
    grep -q '"title":"布局 · 第 2 页' "$EVIDENCE_DIR/browser-results.ndjson" ;;
  rbac-*)
    browser_suite rbac.spec.ts
    grep -q '"title":"RBAC ' "$EVIDENCE_DIR/browser-results.ndjson" ;;
  *)
    browser_suite --grep-invert '(rbac|responsive)\.spec\.ts'
    grep -q '"title":"F03' "$EVIDENCE_DIR/browser-results.ndjson"
    test "$(wc -l < "$EVIDENCE_DIR/browser-results.ndjson")" -ge 8
    grep -q '"title":"W08 ' "$EVIDENCE_DIR/browser-results.ndjson" ;;
esac
test -s "$EVIDENCE_DIR/browser-results.ndjson"
if grep -qv '"status":"passed"' "$EVIDENCE_DIR/browser-results.ndjson";then exit 1;fi
before=$(sql -c "select count(*)||':'||(select count(*) from users)||':'||(select count(*) from roles)||':'||(select count(*) from grants)||':'||(select revision from authorization_state) from audit_logs")
compose restart server
ready
test "$(sql -c "select count(*)||':'||(select count(*) from users)||':'||(select count(*) from roles)||':'||(select count(*) from grants)||':'||(select revision from authorization_state) from audit_logs")" = "$before"
echo "F03 after restart audits:users:roles:grants:revision=$before"
