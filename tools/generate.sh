#!/bin/sh
# Fresh destinations also detect stale files and previously absent directories.
set -eu
dest=$(mktemp -d)
trap 'rm -rf "$dest"' EXIT
cd /workspace
case "$1" in
  generate)
    buf generate -o "$dest"
    for path in server/gen web/src/gen; do
      mkdir -p "$path"
      find "$path" -mindepth 1 -delete
      cp -R "$dest/$path/." "$path/"
    done ;;
  check)
    buf generate -o "$dest/one"
    buf generate -o "$dest/two"
    diff -ru "$dest/one" "$dest/two"
    for path in server/gen web/src/gen; do diff -ru "$path" "$dest/one/$path"; done
    echo 'G03 two reproducible generations, Go and TS trees match' ;;
  negative)
    cp -R buf.yaml buf.gen.yaml buf.lock api "$dest/"
    cd "$dest"
    buf generate -o expected
    cp -R expected trial
    must_differ(){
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
    if [ -f api/device/v1/device.proto ];then
      echo '// drift' >>trial/server/gen/device/v1/device.pb.go
      must_differ device.pb.go
      rm -rf trial/web/src/gen/device
      must_differ device
      echo 'V06 device Go edit and missing TS directory rejected'
    fi ;;
  *) exit 2 ;;
esac
