# Stage 1: Build architecture-independent Next.js static assets on the native builder platform.
FROM --platform=$BUILDPLATFORM node:26-alpine@sha256:6bd9ab43c0ec0190ca7b2d193906cb8b7edf6e7f4afa43ddeccd6452710bffb5 AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: Cross-compile Go binaries natively for the requested target architecture.
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine3.23@sha256:f70850ef6ce341e8b6427f677049145d63c0b7ce002d4d7e3d464828b1b96dcd AS server-builder
ARG TARGETOS
ARG TARGETARCH
ARG HYPERCORD_VERSION=1.6.0
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN test -n "$TARGETOS" && test -n "$TARGETARCH" && \
    CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -ldflags="-s -w -X hypercord/server/internal/api.BuildVersion=${HYPERCORD_VERSION}" -o /out/hypercord-server ./cmd/server && \
    CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -ldflags="-s -w" -o /out/hypercord-mcp ./cmd/mcp && \
    CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -ldflags="-s -w" -o /out/hypercord-kanban-bot ./cmd/kanban-bot

# Stage 3: Minimal runtime image
FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
ARG HYPERCORD_VERSION=dev
ARG HYPERCORD_REVISION=unknown
LABEL org.opencontainers.image.title="HyperCord" \
      org.opencontainers.image.source="https://github.com/nexxrt/safkjkgfasgfkdjalkaffa" \
      org.opencontainers.image.version="${HYPERCORD_VERSION}" \
      org.opencontainers.image.revision="${HYPERCORD_REVISION}"
RUN apk upgrade --no-cache && \
    apk add --no-cache ca-certificates tzdata && \
    addgroup -g 10001 -S hypercord && \
    adduser -u 10001 -S -G hypercord hypercord && \
    mkdir -p /data /app/web/out && \
    chown -R 10001:10001 /data /app

WORKDIR /app
COPY --from=server-builder /out/hypercord-server /app/hypercord-server
COPY --from=server-builder /out/hypercord-mcp /app/hypercord-mcp
COPY --from=server-builder /out/hypercord-kanban-bot /app/hypercord-kanban-bot
COPY --from=web-builder /src/web/out /app/web/out
COPY VERSION /app/VERSION

USER 10001:10001
ENV HTTP_ADDR=:8080 \
    DATA_DIR=/data \
    WEB_DIR=/app/web/out

VOLUME ["/data"]
EXPOSE 8080

CMD ["/app/hypercord-server"]
