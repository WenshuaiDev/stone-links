#!/bin/sh
. ./tools/device/setup.sh
if [ "${1:-}" != reuse ];then build_device;fi
device_up
harness node /checks/device/cases.mjs seed
compose stop server web
docker run --rm --network none -v "${PROJECT}_app-secrets:/app" -v "${PROJECT}_catalog-secrets:/catalog" golang:1.25.5-bookworm sh -ec '
  umask 077
  for issuer in partner_one partner_two partner_twin;do
    openssl rand -hex 32 >/app/$issuer
    cp "/app/$issuer" "/catalog/$issuer"
    chown 65532:65532 "/app/$issuer" "/catalog/$issuer"
  done'
d=server/tests/fixtures
for unit in assembly a b;do sql < "$d/$unit/migration.sql";done
tag=$STONE_TAG
for entry in device main;do
 docker build -q --build-arg "STONE_ENTRY=$entry" -t "stone-links-server:$tag-ab-$entry" -f "$d/Dockerfile" .
 work="$EVIDENCE_DIR/build-$entry"
 mkdir -p "$work/deploy"
 cp deploy/nginx.conf deploy/api-proxy.inc "$work/deploy/"
 composition="$PWD/web/tests/fixtures/both.tsx"
 if [ "$entry" = device ];then composition="$PWD/tools/device/coexist.tsx";fi
 docker run --rm --network none -v "$PWD/web/src:/workspace/web/src:ro" -v "$PWD/web/public:/workspace/web/public:ro" \
   -v "$PWD/web/tests/fixtures:/workspace/web/tests/fixtures:ro" -v "$composition:/workspace/web/tests/fixtures/both.tsx:ro" \
   -v "$PWD/web/index.html:/workspace/web/index.html:ro" -v "$PWD/web/vite.config.ts:/workspace/web/vite.config.ts:ro" \
   -v "$PWD/web/tsconfig.json:/workspace/web/tsconfig.json:ro" -v "$work:/build" \
   "stone-links-tools:$tag" node tests/fixtures/build.mjs both /build/dist
 docker build -q -t "stone-links-web:$tag-ab-$entry" -f "$d/web.Dockerfile" "$work"
 rm -rf "$work"
 for image in browser tools;do docker tag "stone-links-$image:$tag" "stone-links-$image:$tag-ab-$entry";done
done
for phase in installed removed reinstalled;do
 retire=""
 if [ "$phase" = removed ];then
  export STONE_TAG="$tag-ab-main"
  if compose run -T --rm --no-deps catalog;then echo 'unexpected automatic retirement';exit 1;fi
  retire=device
 else
  export STONE_TAG="$tag-ab-device"
 fi
 compose run -T --rm --no-deps -e "RETIRE_MODULES=$retire" catalog
 compose up -d --no-build --force-recreate server web
 ready
 harness node /checks/device/mixed.mjs "$phase"
 compose run --rm --no-deps -T -v "$EVIDENCE_DIR:/evidence" -e EXTENSION_PHASE="$phase" \
   -v "$PWD/tools/device/coexist.spec.ts:/workspace/web/tests/fixtures/extensions.spec.ts:ro" \
   browser pnpm exec playwright test -c tests/fixtures/playwright.fixtures.config.ts --project=chromium
 sql -c "select code,status,definition_version from permissions where module!='device' order by code" >"$EVIDENCE_DIR/$phase.txt"
 cmp "$EVIDENCE_DIR/installed.txt" "$EVIDENCE_DIR/$phase.txt"
 compose stop server web
done
logs
