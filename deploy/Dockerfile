# =============================================================================
# Yabox Multi-Stage Production Dockerfile
# Single static Go binary + hashed SPA assets (zero Caddy/Swoole/Workerman/PHP)
# =============================================================================

# Stage 1: Build Frontend SPA (Vite + React 18 + TypeScript + Tailwind CSS)
FROM node:22-alpine AS frontend-builder
WORKDIR /src/frontend
RUN corepack enable && corepack prepare pnpm@10.13.1 --activate
COPY frontend/package.json frontend/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY frontend/ ./
RUN pnpm build

# Stage 2: Build Static Go Binary (CGO_ENABLED=0, pure-Go SQLite/MySQL/Postgres)
FROM golang:1.26-alpine AS backend-builder
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/yabox ./cmd/yabox

# Stage 3: Minimal Non-Root Production Runtime
FROM alpine:3.21 AS runtime
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -g 10001 -S app \
    && adduser -u 10001 -S -G app -h /app -s /sbin/nologin app \
    && mkdir -p /app /data \
    && chown -R 10001:10001 /app /data

WORKDIR /app
COPY --from=backend-builder --chown=10001:10001 /out/yabox /usr/local/bin/yabox
RUN chmod 555 /usr/local/bin/yabox && ln -s /usr/local/bin/yabox /app/yabox
COPY --from=frontend-builder --chown=10001:10001 /src/frontend/dist /app/web
COPY --chown=10001:10001 deploy/config.example.yaml /app/config.example.yaml

ENV YABOX_SERVER_LISTEN=:8080 \
    YABOX_SERVER_FRONTEND_DIST=/app/web \
    YABOX_DB_DSN=/data/app.db

VOLUME ["/data"]
USER 10001:10001
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/yabox"]
CMD ["serve", "-c", "/data/config.yaml"]
