# Only fixture applications use disposable contexts and images.
stage_inputs() {
  docker run --rm --user "$(id -u):$(id -g)" --network none -v "$PWD:/tree:ro" -v "$1:/work" \
    python:3.13-alpine python -B /tree/tests/architecture/extensions/stage.py "$2"
}

build_fixtures() {
  docker build -q -t "stone-links-server:$STONE_TAG" -f tests/architecture/extensions/server.Dockerfile "$1"
  docker run --rm --user "$(id -u):$(id -g)" --network none --tmpfs /workspace/web/node_modules/.vite-temp:mode=1777 \
    -v "$1/web/src:/workspace/web/src:ro" -v "$1/web/public:/workspace/web/public:ro" \
    -v "$1/web/tests/fixtures:/workspace/web/tests/fixtures:ro" -v "$1/web/index.html:/workspace/web/index.html:ro" \
    -v "$1/web/vite.config.ts:/workspace/web/vite.config.ts:ro" -v "$1/web/tsconfig.json:/workspace/web/tsconfig.json:ro" \
    -v "$1:/build" "stone-links-tools:$base_tag" node tests/fixtures/build.mjs "$2" /build/dist
  docker build -q -t "stone-links-web:$STONE_TAG" -f tests/architecture/extensions/web.Dockerfile "$1"
  for image in tools browser; do
    docker tag "stone-links-$image:$base_tag" "stone-links-$image:$STONE_TAG"
  done
}

prepare_providers() {
  docker run --rm --network none -v "${PROJECT}_app-secrets:/app" -v "${PROJECT}_catalog-secrets:/catalog" \
    -v "${PROJECT}_fixtures:/fixture" golang:1.25.5-bookworm sh -ec '
      umask 077
      for issuer in partner_one partner_two partner_twin; do
        openssl rand -hex 32 > /fixture/$issuer
        for path in /app /catalog; do
          cp /fixture/$issuer "$path/$issuer"
          chown 65532:65532 "$path/$issuer"
        done
      done'
}
