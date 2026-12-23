FROM node:22.22.0-bookworm-slim AS tools
WORKDIR /workspace/web
RUN npm install -g pnpm@10.24.0
COPY web/package.json web/pnpm-lock.yaml ./
RUN --mount=type=cache,target=/pnpm/store pnpm install --frozen-lockfile --store-dir=/pnpm/store
FROM tools AS build
ARG STONE_ENTRY=main
ARG VITE_SITE_NAME
ARG VITE_SITE_TITLE
ARG VITE_SITE_ICON
ARG VITE_SITE_BACKGROUND
ARG VITE_SITE_PRIMARY
COPY web/tsconfig.json web/vite.config.ts web/index.html ./
COPY web/public ./public
COPY web/src ./src
RUN pnpm run build
FROM nginx:1.28.1-alpine AS release
COPY deploy/api-proxy.inc /etc/nginx/api-proxy.inc
COPY deploy/nginx.conf /etc/nginx/nginx.conf
COPY --from=build /workspace/web/dist/ /srv/
EXPOSE 443
