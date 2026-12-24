#!/bin/sh
# Run the same public checks against one immutable copy. Never use the
# developer's active projects, registry credentials or database as fixtures.
set -eu
. ./tools/lib/common.sh
check_environment
unset GEN_FIXTURE
prepare_evidence verify
root=$PWD
mkdir "$EVIDENCE_DIR/stages"

inputs() {
  docker run --rm --user "$(id -u):$(id -g)" --network none -v "$1:/tree:ro" -v "$EVIDENCE_DIR:/out" \
    python:3.13-alpine python -B /tree/tools/check/inputs.py "$2"
}

stage() {
  label=$1
  shift
  started=$(date +%s)
  log="$EVIDENCE_DIR/stages/$label.log"
  step "开始 $label"
  "$@" >"$log" 2>&1 || {
    tail -50 "$log"
    fail "$label 未通过，请检查 $log"
  }
  if grep -E -- '--- SKIP:|[1-9][0-9]* (skipped|todo|pending)|\[skipped\]' "$log" >/dev/null; then
    fail "$label 存在跳过的测试，请检查 $log"
  fi
  elapsed=$(($(date +%s)-started))
  grep -E '^(PASS |protected |[A-Z][0-9][0-9] |ok[[:space:]]|.{0,12}Tests  |Browser suite)' "$log" | tail -18 || :
  printf '%s\t%s\n' "$label" "$elapsed" >> "$EVIDENCE_DIR/stages.tsv"
  printf 'PASS %s  %ss\n' "$label" "$elapsed"
}

docker version --format '{{.Server.Version}} {{.Server.Os}} {{.Server.Arch}}'
docker compose version
docker info --format 'CPU={{.NCPU}} memory={{.MemTotal}}'
[ "$(docker info --format '{{.NCPU}}')" -ge 4 ] || fail '完整验收至少需要 4 个 CPU'
inputs "$root" freeze
cd "$EVIDENCE_DIR/source"
stage check sh tools/check/check.sh check
stage test-integration sh tools/test/run.sh test-integration --reuse
stage build sh tools/build/build.sh --no-cache
docker image inspect --format '{{.Id}}' "stone-links-server:$STONE_TAG" "stone-links-web:$STONE_TAG" >"$EVIDENCE_DIR/images.txt"
stage test-contract sh tools/test/run.sh test-contract --reuse
stage test-e2e sh tools/test/run.sh test-e2e --reuse
stage operations sh tools/test/run.sh operations --reuse
stage extensions env EVIDENCE_DIR="$EVIDENCE_DIR/extensions" sh tests/architecture/extensions/matrix.sh
stage coexistence env EVIDENCE_DIR="$EVIDENCE_DIR/coexistence" sh tests/architecture/extensions/coexist.sh
stage third-role env EVIDENCE_DIR="$EVIDENCE_DIR/third-role" sh tests/architecture/builtin-roles/run.sh
stage test-performance sh tools/test/run.sh test-performance --reuse
stage release sh tests/release/images.sh

# Both the checkout and the working copy must still match the starting inputs.
inputs "$PWD" check
inputs "$root" check
report() {
  docker run --rm --network none -v "$PWD:/tree:ro" -v "$EVIDENCE_DIR:/out" \
    python:3.13-alpine python -B /tree/tools/test/report.py "$@"
}
if report missing >"$EVIDENCE_DIR/omission.txt" 2>&1; then fail '遗漏接口未被拦截'; fi
grep -q 'deliberately missing GetMe' "$EVIDENCE_DIR/omission.txt"
if report missing-device >"$EVIDENCE_DIR/device-omission.txt" 2>&1; then fail '遗漏设备回执未被拦截'; fi
grep -q 'generated success GetMaterialOperation' "$EVIDENCE_DIR/device-omission.txt"
docker run --rm --network none -v "$PWD:/tree:ro" -v "$EVIDENCE_DIR:/out" \
  python:3.13-alpine python -B /tree/tools/test/omissions.py >"$EVIDENCE_DIR/omissions.log"
cat "$EVIDENCE_DIR/omissions.log"
report
cd "$root"
rm -rf "$EVIDENCE_DIR/source"
printf 'PASS verify  %s/report.json\n' "$EVIDENCE_DIR"
