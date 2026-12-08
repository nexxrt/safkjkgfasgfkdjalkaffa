#!/usr/bin/env bash
# HyperCord Self-Hosted Server One-Line Installer (HTTPS-only, Docker Compose + Caddy + coturn)
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/nexxrt/safkjkgfasgfkdjalkaffa/main/scripts/install-server.sh | bash
# Or with options:
#   HYPERCORD_DOMAIN=chat.example.com HYPERCORD_DIR=/opt/hypercord bash install-server.sh
set -euo pipefail

REPO="${HYPERCORD_REPO:-nexxrt/safkjkgfasgfkdjalkaffa}"
INSTALL_DIR="${HYPERCORD_DIR:-/opt/hypercord}"
DOMAIN="${HYPERCORD_DOMAIN:-}"
TAG="${HYPERCORD_VERSION:-}"
IMAGE_REPO="${HYPERCORD_IMAGE_REPO:-ghcr.io/nexxrt/hypercord}"
IMAGE_DIGEST="${HYPERCORD_IMAGE_DIGEST:-}"

log() { printf '[hypercord-server] %s\n' "$*"; }
die() { printf '[hypercord-server] ERROR: %s\n' "$*" >&2; exit 1; }

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || die "Required command '$1' is not installed."
}

require_cmd curl
require_cmd docker
require_cmd openssl

if ! docker compose version >/dev/null 2>&1; then
  die "'docker compose' plugin is required (Docker Engine v24+)."
fi

if [[ -z "$TAG" ]]; then
  log "Resolving latest stable release from GitHub API..."
  release_json="$(curl --proto '=https' --tlsv1.2 -fsSL "https://api.github.com/repos/${REPO}/releases/latest")"
  TAG="$(printf '%s\n' "$release_json" \
    | grep -oE '"tag_name"[[:space:]]*:[[:space:]]*"[^"]*"' \
    | head -n 1 \
    | sed -E 's/.*"([^"]*)"$/\1/')"
fi
[[ "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "Invalid or unresolved release tag (got: '${TAG}'). Set HYPERCORD_VERSION=vX.Y.Z."

if [[ -z "$DOMAIN" ]]; then
  if [[ -t 0 ]]; then
    printf 'Enter your HyperCord HTTPS domain (e.g. hc.example.com): '
    read -r DOMAIN
  else
    DOMAIN="localhost"
  fi
fi
DOMAIN="$(printf '%s' "$DOMAIN" | tr -d ' \t\r\n')"
[[ "$DOMAIN" =~ ^[a-zA-Z0-9]([a-zA-Z0-9.-]*[a-zA-Z0-9])?$ ]] || die "Invalid HYPERCORD_DOMAIN '${DOMAIN}'."

log "Preparing installation directory: ${INSTALL_DIR} (release ${TAG})"
mkdir -p "${INSTALL_DIR}/deploy/coturn"
chmod 755 "${INSTALL_DIR}"

TMP_FETCH="$(mktemp -d)"
trap 'rm -rf "$TMP_FETCH"' EXIT

RAW_BASE="https://raw.githubusercontent.com/${REPO}/${TAG}"
for rel in deploy/docker-compose.yml deploy/Caddyfile deploy/coturn/turnserver.conf .env.example; do
  log "Fetching ${rel}..."
  tmp_file="${TMP_FETCH}/$(basename "$rel")"
  curl --proto '=https' --tlsv1.2 -fsSL "${RAW_BASE}/${rel}" -o "$tmp_file"
  mv -f "$tmp_file" "${INSTALL_DIR}/${rel}"
done

if [[ ! -f "${INSTALL_DIR}/firebase-sa.json" ]]; then
  printf '{}\n' > "${INSTALL_DIR}/firebase-sa.json"
  # Container runs as non-root UID 10001; placeholder {} must be readable by it.
  chmod 644 "${INSTALL_DIR}/firebase-sa.json"
fi

if [[ ! -f "${INSTALL_DIR}/.env" ]]; then
  SETUP_TOKEN="$(openssl rand -hex 24)"
  TURN_SECRET="$(openssl rand -hex 32)"
  cat > "${INSTALL_DIR}/.env" <<EOF
DOMAIN=${DOMAIN}
SETUP_TOKEN=${SETUP_TOKEN}
MAX_USERS=10
MAX_BOTS=10
MCP_ENABLED=true
HTTP_ADDR=:8080
DATA_DIR=/data
TURN_REALM=${DOMAIN}
TURN_HOST=${DOMAIN}
TURN_SECRET=${TURN_SECRET}
TURN_PORT=3478
TURN_TLS_PORT=5349
TURN_TTL_HOURS=12
SFU_UDP_PORT=50000
SFU_TCP_PORT=50000
SFU_NAT_1TO1_IP=auto
STORAGE_QUOTA_GB=20
MAX_FILE_GB=4
FILE_TTL_DAYS=30
MESSAGE_RETENTION_DAYS=0
LOG_LEVEL=info
EOF
  chmod 600 "${INSTALL_DIR}/.env"
  log "Generated fresh ${INSTALL_DIR}/.env (chmod 600). Read SETUP_TOKEN there for first-time admin registration."
else
  log "Preserving existing ${INSTALL_DIR}/.env (never overwriting secrets)."
fi

if [[ -n "$IMAGE_DIGEST" ]]; then
  [[ "$IMAGE_DIGEST" =~ ^sha256:[a-f0-9]{64}$ ]] || die "Invalid HYPERCORD_IMAGE_DIGEST format."
  IMAGE_REF="${IMAGE_REPO}@${IMAGE_DIGEST}"
else
  IMAGE_REF="${IMAGE_REPO}:${TAG}"
fi

cat > "${INSTALL_DIR}/deploy/image.env" <<EOF
HYPERCORD_IMAGE=${IMAGE_REF}
EOF
chmod 640 "${INSTALL_DIR}/deploy/image.env"

log "Pulling HyperCord container image (${IMAGE_REF})..."
docker compose \
  --env-file "${INSTALL_DIR}/.env" \
  --env-file "${INSTALL_DIR}/deploy/image.env" \
  -p deploy \
  --project-directory "${INSTALL_DIR}/deploy" \
  -f "${INSTALL_DIR}/deploy/docker-compose.yml" \
  pull

log "Starting HyperCord stack..."
docker compose \
  --env-file "${INSTALL_DIR}/.env" \
  --env-file "${INSTALL_DIR}/deploy/image.env" \
  -p deploy \
  --project-directory "${INSTALL_DIR}/deploy" \
  -f "${INSTALL_DIR}/deploy/docker-compose.yml" \
  up -d --remove-orphans

log "Waiting for local health check..."
for ((attempt = 1; attempt <= 20; attempt++)); do
  if docker compose \
    --env-file "${INSTALL_DIR}/.env" \
    --env-file "${INSTALL_DIR}/deploy/image.env" \
    -p deploy \
    --project-directory "${INSTALL_DIR}/deploy" \
    -f "${INSTALL_DIR}/deploy/docker-compose.yml" \
    exec -T server wget -q -O /dev/null http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
    log "HyperCord server ${TAG} is running and healthy at https://${DOMAIN}"
    exit 0
  fi
  sleep 2
done

die "Container started, but /healthz did not report healthy in time. Check 'docker compose logs'."
