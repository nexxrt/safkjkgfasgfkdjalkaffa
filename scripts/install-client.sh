#!/usr/bin/env bash
# HyperCord Linux Client & MCP CLI One-Line Installer (HTTPS-only + strict SHA-256 verification)
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/nexxrt/safkjkgfasgfkdjalkaffa/main/scripts/install-client.sh | bash
# Options:
#   --version vX.Y.Z   Install a specific release version (defaults to latest)
#   --mcp              Also install hypercord-mcp CLI binary
#   --mcp-only         Install only hypercord-mcp CLI binary
#   --dir PATH         Install directory (default: $HOME/.local/bin)
set -euo pipefail

REPO="${HYPERCORD_REPO:-nexxrt/safkjkgfasgfkdjalkaffa}"
TAG="${HYPERCORD_VERSION:-}"
INSTALL_DIR="${HOME}/.local/bin"
INSTALL_DESKTOP=true
INSTALL_MCP=false

log() { printf '[hypercord-client] %s\n' "$*"; }
die() { printf '[hypercord-client] ERROR: %s\n' "$*" >&2; exit 1; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version)
      [[ $# -ge 2 && -n "${2:-}" ]] || die "--version requires a release tag (e.g. v1.6.0)."
      TAG="$2"
      shift 2
      ;;
    --dir)
      [[ $# -ge 2 && -n "${2:-}" ]] || die "--dir requires a directory path."
      INSTALL_DIR="$2"
      shift 2
      ;;
    --mcp)
      INSTALL_MCP=true
      shift
      ;;
    --mcp-only)
      INSTALL_DESKTOP=false
      INSTALL_MCP=true
      shift
      ;;
    -h|--help)
      printf 'Usage: %s [--version vX.Y.Z] [--dir PATH] [--mcp] [--mcp-only]\n' "$0"
      exit 0
      ;;
    *)
      printf 'Unknown option: %s\n' "$1" >&2
      exit 2
      ;;
  esac
done

command -v curl >/dev/null 2>&1 || die "curl is required."
command -v sha256sum >/dev/null 2>&1 || die "sha256sum is required."
command -v install >/dev/null 2>&1 || die "install is required."
if [[ "$INSTALL_DESKTOP" == true ]]; then
  command -v tar >/dev/null 2>&1 || die "tar is required."
fi

ARCH_RAW="$(uname -m)"
case "$ARCH_RAW" in
  x86_64|amd64) GO_ARCH="amd64"; LINUX_ARCH="x86_64" ;;
  aarch64|arm64) GO_ARCH="arm64"; LINUX_ARCH="arm64" ;;
  *) die "Unsupported Linux CPU architecture: ${ARCH_RAW}" ;;
esac

if [[ -z "$TAG" ]]; then
  log "Resolving latest HyperCord release..."
  release_json="$(curl --proto '=https' --tlsv1.2 -fsSL "https://api.github.com/repos/${REPO}/releases/latest")"
  TAG="$(printf '%s\n' "$release_json" \
    | grep -oE '"tag_name"[[:space:]]*:[[:space:]]*"[^"]*"' \
    | head -n 1 \
    | sed -E 's/.*"([^"]*)"$/\1/')"
fi
[[ "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "Invalid or unresolved release tag (got: '${TAG}')."

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
log "Downloading SHA256SUMS for ${TAG}..."
curl --proto '=https' --tlsv1.2 -fsSL "${BASE_URL}/SHA256SUMS" -o "${TMP_DIR}/SHA256SUMS"

verify_and_download() {
  local asset="$1"
  local expected
  expected="$(awk -v target="$asset" '{gsub(/^\*/, "", $2); if ($2 == target) {print tolower($1); exit}}' "${TMP_DIR}/SHA256SUMS")"
  [[ "$expected" =~ ^[a-f0-9]{64}$ ]] || die "Asset '${asset}' not found in SHA256SUMS for ${TAG}."

  log "Downloading ${asset}..."
  curl --proto '=https' --tlsv1.2 -fsSL "${BASE_URL}/${asset}" -o "${TMP_DIR}/${asset}"
  local actual
  actual="$(sha256sum "${TMP_DIR}/${asset}" | awk '{print tolower($1)}')"
  if [[ "$actual" != "$expected" ]]; then
    die "SHA-256 verification FAILED for ${asset}! Expected ${expected}, got ${actual}."
  fi
  log "Verified SHA-256 for ${asset}: ${actual}"
}

mkdir -p "$INSTALL_DIR"

if [[ "$INSTALL_DESKTOP" == true ]]; then
  if [[ "$LINUX_ARCH" != "x86_64" ]]; then
    die "Linux desktop package is currently published for x86_64. Use --mcp-only on ${LINUX_ARCH} or build from linux/."
  fi
  DESKTOP_ASSET="HyperCord-linux-x86_64.tar.gz"
  verify_and_download "$DESKTOP_ASSET"
  tar -xzf "${TMP_DIR}/${DESKTOP_ASSET}" -C "${TMP_DIR}"
  install -m 755 "${TMP_DIR}/hypercord-linux" "${INSTALL_DIR}/hypercord-linux"

  APPS_DIR="${HOME}/.local/share/applications"
  mkdir -p "$APPS_DIR"
  cat > "${APPS_DIR}/hypercord.desktop" <<EOF
[Desktop Entry]
Name=HyperCord
Comment=Private E2EE Messenger
Exec=${INSTALL_DIR}/hypercord-linux %U
Terminal=false
Type=Application
Categories=Network;InstantMessaging;Chat;
StartupWMClass=HyperCord
EOF
  log "Installed HyperCord Desktop to ${INSTALL_DIR}/hypercord-linux"
fi

if [[ "$INSTALL_MCP" == true ]]; then
  MCP_ASSET="hypercord-mcp-linux-${GO_ARCH}"
  verify_and_download "$MCP_ASSET"
  install -m 755 "${TMP_DIR}/${MCP_ASSET}" "${INSTALL_DIR}/hypercord-mcp"
  log "Installed hypercord-mcp to ${INSTALL_DIR}/hypercord-mcp"
fi

case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *) log "Add ${INSTALL_DIR} to your PATH to launch directly from terminal." ;;
esac

log "Done! HyperCord ${TAG} installed cleanly."
