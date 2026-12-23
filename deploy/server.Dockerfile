FROM golang:1.25.5-bookworm AS build
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY server/cmd ./cmd
COPY server/internal ./internal
COPY server/migrations ./migrations
COPY server/gen ./gen
ARG STONE_VERSION=dev
ARG STONE_ENTRY=main
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    case "$STONE_VERSION" in ""|*[!a-zA-Z0-9_.-]*) exit 1;; esac && \
    case "$STONE_ENTRY" in main|device) ;; *) exit 1;; esac && \
    CGO_ENABLED=0 go build -tags="$STONE_ENTRY" -mod=readonly -trimpath -ldflags="-s -w -X main.version=$STONE_VERSION" -o /out/ ./cmd/server ./cmd/stone

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/server /server
COPY --from=build /out/stone /stone
COPY deploy/password-deny-v1.txt /etc/stone/password-deny-v1.txt
USER 65532:65532
ENTRYPOINT ["/server"]
CMD ["serve"]
