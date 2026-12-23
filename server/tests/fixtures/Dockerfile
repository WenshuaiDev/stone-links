FROM golang:1.25.5-bookworm AS build
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY server/ ./
ARG STONE_ENTRY=main
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
 CGO_ENABLED=0 go build -tags="$STONE_ENTRY" -mod=readonly -trimpath -ldflags="-s -w" -o /out/server ./tests/fixtures/assembly
FROM scratch
COPY --from=build /out/server /server
COPY deploy/password-deny-v1.txt /etc/stone/password-deny-v1.txt
USER 65532:65532
ENTRYPOINT ["/server"]
CMD ["serve"]
