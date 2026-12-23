#!/bin/sh
set -eu

# The same entry point runs Buf inside the container without a host install.
generator() {
  mounted=ro
  if [ "$1" = generate ]; then mounted=rw; fi
  if [ -n "${GEN_FIXTURE:-}" ]; then
    case "$GEN_FIXTURE" in a|b) ;; *) exit 2 ;; esac
    docker run --rm -v "$PWD/server/tests/fixtures/$GEN_FIXTURE:/workspace:$mounted" \
      -v stoneauth-buf:/root/.cache/buf "stone-gen:$STONE_TAG" sh -ec '
        if [ "$1" = generate ]; then
          buf format -w api
          buf lint
          buf generate --clean
        else
          buf lint
          buf generate -o /tmp/out
          diff -ru gen /tmp/out/gen
          diff -ru schema /tmp/out/schema
        fi' fixture "$1"
    return
  fi
  docker run --rm -v "$PWD:/workspace:$mounted" -v stoneauth-buf:/root/.cache/buf \
    "stone-gen:$STONE_TAG" sh /workspace/tools/build/generate.sh container "$1"
}

if [ "$1" != container ]; then
  . ./tools/lib/common.sh
  . ./tools/lib/images.sh
  check_environment
  image generator
  case "$1" in
    generate) generator generate ;;
    check-generated) generator check; generator negative ;;
    *) exit 2 ;;
  esac
  exit 0
fi
shift
dest=$(mktemp -d)
trap 'rm -rf "$dest"' EXIT
cd /workspace

install_generated() {
  for path in server/gen web/src/gen; do
    mkdir -p "$2/$path"
    find "$2/$path" -mindepth 1 -delete
    cp -R "$1/$path/." "$2/$path/"
  done
}

case "$1" in
  generate)
    buf generate -o "$dest"
    install_generated "$dest" /workspace ;;
  check)
    buf generate -o "$dest/one"
    buf generate -o "$dest/two"
    diff -ru "$dest/one" "$dest/two"
    for path in server/gen web/src/gen; do
      diff -ru "$path" "$dest/one/$path"
      mkdir -p "$dest/installed/$path"
      touch "$dest/installed/$path/stale"
    done
    install_generated "$dest/one" "$dest/installed"
    diff -ru "$dest/one" "$dest/installed"
    echo 'G03 two reproducible generations, Go and TS trees match' ;;
  negative)
    cp -R buf.yaml buf.gen.yaml buf.lock api "$dest/"
    cd "$dest"
    buf generate -o expected
    cp -R expected trial
    must_differ() {
      rc=0
      diff -ru expected trial > report || rc=$?
      test "$rc" = 1
      grep -F "$1" report | head -1
      grep -qF "$1" report
      rm -rf trial
      cp -R expected trial
    }
    sed -i 's/message ApiError {/message ApiError { string extra = 15;/' api/common/v1/error.proto
    buf generate -o trial
    must_differ error.pb.go
    echo "// drift" >> trial/web/src/gen/common/v1/error_pb.ts
    must_differ error_pb.ts
    touch trial/server/gen/unexpected.go
    must_differ unexpected.go
    rm trial/web/src/gen/common/v1/error_pb.ts
    must_differ error_pb.ts
    # Independently detect a changed HTTP binding even when message types match.
    sed -i 's/message ApiError { string extra = 15;/message ApiError {/' api/common/v1/error.proto
    sed -i 's|/api/v1/auth/login|/api/v1/auth/changed|' api/identity/v1/auth.proto
    buf generate -o trial
    must_differ auth_http.pb.go
    echo 'G04 all five negative controls rejected'
    echo '// drift' >> trial/server/gen/device/v1/device.pb.go
    must_differ device.pb.go
    rm -rf trial/web/src/gen/device
    must_differ device
    echo 'V06 device Go edit and missing TS directory rejected' ;;
  *) exit 2 ;;
esac
