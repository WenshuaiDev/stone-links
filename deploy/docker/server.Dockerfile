FROM golang:1.25.5-bookworm AS build
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY server/cmd ./cmd
COPY server/internal ./internal
COPY server/migrations ./migrations
COPY server/gen ./gen
ARG STONE_VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    case "$STONE_VERSION" in ""|*[!a-zA-Z0-9_.-]*) exit 1;; esac && \
    CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w -X main.version=$STONE_VERSION" -o /out/ ./cmd/server ./cmd/stone

FROM debian:bookworm-slim AS converter
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
# Local, offline conversion runs as the same unprivileged user with a separate resource limit.
RUN sed -i 's@http://@https://@g' /etc/apt/sources.list.d/debian.sources && apt-get update && \
    apt-get install -y --no-install-recommends python3-pil python3-fitz python3-seccomp python3-defusedxml && \
    rm -rf /var/lib/apt/lists/*
# Copy the offline processor and its runtime dependencies, without a shell,
# package manager, network clients or their test data in production layers.
RUN set -eu; \
    mkdir /runtime; \
    cp -a --parents /usr/bin/python3 /usr/bin/python3.11 /usr/lib/python3.11 /usr/lib/python3/dist-packages /runtime; \
    find /runtime -type d -name __pycache__ -prune -exec rm -rf {} +; \
    ldd /usr/bin/python3 /usr/lib/python3.11/lib-dynload/*.so /usr/lib/python3/dist-packages/*.so \
        /usr/lib/python3/dist-packages/fitz/*.so /usr/lib/python3/dist-packages/PIL/*.so \
        | awk '$2 == "=>" && $3 ~ /^\// { print $3 } $1 ~ /^\// && $2 ~ /^\(/ { print $1 }' \
        | sort -u | xargs -r cp --parents -L -t /runtime
FROM scratch
COPY --from=converter /runtime/ /
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/server /server
COPY --from=build /out/stone /stone
COPY deploy/config/password-deny-v1.txt /etc/stone/password-deny-v1.txt
USER 65532:65532
ENTRYPOINT ["/server"]
CMD ["serve"]
