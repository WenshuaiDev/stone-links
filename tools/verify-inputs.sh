#!/bin/sh
# Create a physical copy, with no fixture code, for base and release tests.
set -eu
mode=$1
tree=$EVIDENCE_DIR/$mode
mkdir -p "$tree"
freeze() {
 docker run --rm --network none -v "$PWD:/tree:ro" -v "$tree:/out" python:3.13-alpine python -B /tree/tools/tree.py "$1"
}
if [ -e "$tree/source" ];then echo "use a fresh EVIDENCE_DIR for $mode";exit 2;fi
freeze "$mode"
export STONE_TAG="$STONE_TAG-$mode"
case "$mode" in
 base)
   (cd "$tree/source" && EVIDENCE_DIR="$tree" sh tools/check.sh base-suite)
   evidence(){
     docker run --rm --network none -v "$tree/source:/tree:ro" -v "$tree:/out" python:3.13-alpine python -B /tree/tools/check-evidence.py "$@"
   }
   evidence
   if evidence missing >"$tree/omission.txt" 2>&1;then echo "RPC omission permitted";exit 1;fi
   grep -q 'deliberately missing GetMe' "$tree/omission.txt"
   echo "OP01 omitted RPC blocked"
   ;;
 release)
   (
     cd "$tree/source"
     EVIDENCE_DIR="$tree" sh tools/check.sh build
     docker image save "stone-links-server:$STONE_TAG" "stone-links-web:$STONE_TAG" |
       docker run -i --rm --network none -v "$PWD/tools:/checks:ro" python:3.13-alpine python -B /checks/layers.py
     docker run --rm -v "$PWD/server:/app:ro" -w /app -v "$GO_MOD_VOLUME:/go/pkg/mod" -v "$GO_BUILD_VOLUME:/root/.cache/go-build" golang:1.25.5-bookworm go list -mod=readonly -deps ./cmd/server ./cmd/stone >"$tree/go-deps.txt"
     if grep -Eq '/(fixtures|tests|extensions)/' "$tree/go-deps.txt";then echo 'forbidden server dependency';exit 1;fi
     docker run --rm -v "$PWD/server:/app:ro" -w /app -v "$GO_MOD_VOLUME:/go/pkg/mod" -v "$GO_BUILD_VOLUME:/root/.cache/go-build" golang:1.25.5-bookworm go list -mod=readonly -deps -f '{{.ImportPath}} {{join .Imports ","}}' ./cmd/server ./cmd/stone > "$tree/go-imports.txt"
     cp web/pnpm-lock.yaml server/go.sum buf.lock "$tree/"
     docker build -q -t "stone-links-tools:$STONE_TAG" --target tools -f deploy/web.Dockerfile .
     docker run --rm --network none "stone-links-tools:$STONE_TAG" pnpm list --prod --depth Infinity --json > "$tree/runtime-npm.json"
     EVIDENCE_DIR="$tree" sh tools/isolated.sh release
   )
   ;;
 extensions) (cd "$tree/source" && EVIDENCE_DIR="$tree" sh server/tests/fixtures/matrix.sh) ;;
 device) (cd "$tree/source" && EVIDENCE_DIR="$tree" sh tools/device/verify.sh) ;;
 *) exit 2 ;;
esac
if [ "$mode" = device ];then freeze check-device; else freeze check;fi
if [ -d "$tree/source" ];then rm -rf "$tree/source";fi
echo "PASS verify-$mode"
