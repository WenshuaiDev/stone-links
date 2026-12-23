FROM golang:1.25.5-bookworm AS trust
FROM node:22.22.0-bookworm-slim AS packages
# Keep browser downloads independent of the cold production build's npm layer.
ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright
WORKDIR /workspace/web
RUN npm install -g pnpm@10.24.0
COPY web/package.json web/pnpm-lock.yaml ./
RUN --mount=type=cache,target=/pnpm/store pnpm install --frozen-lockfile --store-dir=/pnpm/store

FROM packages AS downloads
ENV PLAYWRIGHT_DOWNLOAD_CONNECTION_TIMEOUT=120000
ARG PLAYWRIGHT_DOWNLOAD_HOST=https://playwright.download.prss.microsoft.com/dbazure/download/playwright
RUN pnpm exec playwright install --only-shell chromium
COPY deploy/docker/install-webkit.mjs /checks/install-webkit.mjs
RUN if [ "$(uname -m)" = aarch64 ]; then node /checks/install-webkit.mjs; else pnpm exec playwright install webkit; fi

FROM packages
COPY --from=trust /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
ARG DEBIAN_MIRROR=https://mirrors.cloud.tencent.com
RUN --mount=type=cache,target=/var/cache/apt,sharing=locked \
    sed -i "s|http://deb.debian.org|$DEBIAN_MIRROR|g" /etc/apt/sources.list.d/debian.sources && \
    echo 'Acquire::Retries "4";' > /etc/apt/apt.conf.d/80-retries && \
    rm -f /etc/apt/apt.conf.d/docker-clean && \
    pnpm exec playwright install-deps chromium webkit && \
    apt-get install -y --no-install-recommends fonts-noto-cjk && rm -rf /var/lib/apt/lists/*
COPY --from=downloads /ms-playwright /ms-playwright
COPY web/ ./
