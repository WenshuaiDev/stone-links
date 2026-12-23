FROM golang:1.25.5-bookworm AS go-tools
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11 && \
    go install github.com/go-kratos/kratos/cmd/protoc-gen-go-http/v3@v3.0.0-20260626125723-668db92c2c00
FROM node:22.22.0-bookworm-slim
COPY --from=go-tools /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
RUN npm install -g @bufbuild/buf@1.60.0 @bufbuild/protoc-gen-es@2.17.0
COPY --from=go-tools /go/bin/ /usr/local/bin/
WORKDIR /workspace
