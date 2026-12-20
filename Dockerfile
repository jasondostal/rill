# Multi-stage build producing a single ~20MB alpine image with rill + the
# SvelteKit frontend embedded into the binary via //go:embed. No nginx, no
# separate frontend container, no per-deploy build of the SPA.
#
# All base images pinned by digest so a rebuild can't pick up a different
# upstream image silently. Refresh by re-pulling and updating the digest
# in the same commit.

# Stage 1: build the SvelteKit SPA. Output lands in frontend/build/ as
# static HTML + per-route shells + content-hashed _app/immutable/ chunks.
FROM node:22-bookworm-slim@sha256:bb1bfa8eeb0ecbb463fc52f1b689d147b73f53cc57ab6cf0d22eb27504e27070 AS frontend-builder
WORKDIR /app/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

# Stage 2: build the Go binary. The SvelteKit build is copied into the
# embed directory (overwriting the committed placeholder) before `go build`,
# so //go:embed all:webui captures the real bundle. -trimpath strips host
# paths from the binary so the image doesn't leak /home/<user>/... into
# stack traces or debug info.
FROM golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN rm -rf internal/server/webui/*
COPY --from=frontend-builder /app/frontend/build/ internal/server/webui/
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o rill ./cmd/rill

# Stage 3: minimal runtime. Alpine for curl-based healthcheck; the binary
# is static so it runs unmodified.
FROM alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e
RUN apk add --no-cache 'busybox>=1.38.0-r12' ca-certificates curl
RUN adduser -D -h /app rill && mkdir -p /var/lib/rill && chown rill:rill /var/lib/rill
COPY --from=builder /app/rill /usr/local/bin/rill
USER rill
WORKDIR /app
EXPOSE 8080
# Healthcheck honors RILL_PORT so the image works regardless of which port
# the operator binds.
HEALTHCHECK --interval=15s --timeout=3s --retries=3 \
  CMD curl -sf "http://localhost:${RILL_PORT:-8080}/health" || exit 1
ENTRYPOINT ["rill"]
# Default sub-command. Without this the image runs `rill` (help text) and
# exits — fine for one-shot CLI invocations like `docker run rill admin …`
# (compose `command:` overrides), but bad for a service that should serve
# by default. Compose deployments no longer need `command: ["serve"]`.
CMD ["serve"]
