# All product builds use the same source and tags. Only the CI/release path
# explicitly requires a cold build. Test drivers are never copied into them.
go_image=golang:1.25.5-bookworm

go_checks() {
  docker run --rm -v "$PWD/server:/workspace/server:ro" -v "$GO_MOD_VOLUME:/go/pkg/mod" \
    -v "$GO_BUILD_VOLUME:/root/.cache/go-build" -w /workspace/server "$go_image" "$@"
}

image() {
  component=$1
  shift
  case "$component" in
    generator) target=stone-gen; file=generator ;;
    tools) target=stone-links-tools; file=web; set -- --target tools "$@" ;;
    server) target=stone-links-server; file=server; set -- --build-arg "STONE_VERSION=$STONE_TAG" "$@" ;;
    web|browser) target=stone-links-$component; file=$component ;;
    *) fail "未知镜像 $component" ;;
  esac
  docker build -q -t "$target:$STONE_TAG" -f "deploy/docker/$file.Dockerfile" "$@" .
}

production() {
  image server "$@"
  image web "$@"
}
