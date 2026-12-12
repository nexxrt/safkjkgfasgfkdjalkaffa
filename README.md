![HyperCord](hypercord_banner.png)

HyperCord is a private, self-hosted, invite-only **end-to-end encrypted (E2EE)** messenger for a trusted crew of 2–10+. Built on an evolving **v2.0 Core + Modules architecture**, it combines text channels & private 2-party DMs, Discord-style multi-user Go-SFU voice channels alongside direct 1-on-1 P2P calls, screen sharing, resumable encrypted file transfers, and toggleable built-in/third-party modules (Kanban v2, Whiteboard, Zero-Knowledge MCP, Tamagotchi) in one self-hosted stack.

## Table of Contents

- [One-Line Installation (Server & Client)](#one-line-installation-server--client)
- [Project Layout](#project-layout)
- [Features](#features)
- [Local Development](#local-development)
- [Production Deployment](#production-deployment)
- [Testing](#testing)
- [Documentation](#documentation)
- [Copyright and licensing](#copyright-and-licensing)

---

## One-Line Installation (Server & Client)

> All installers enforce HTTPS (`TLS 1.2+`) and verify release binaries against `SHA256SUMS` before installing.

### Server (Ubuntu/Linux VPS with Docker Compose + Caddy + coturn)

```bash
curl -fsSL https://raw.githubusercontent.com/nexxrt/safkjkgfasgfkdjalkaffa/main/scripts/install-server.sh | sudo HYPERCORD_DOMAIN=hc.example.com bash
```

Optional environment variables: `HYPERCORD_DIR=/opt/hypercord`, `HYPERCORD_VERSION=vX.Y.Z`, `HYPERCORD_IMAGE_DIGEST=sha256:...`. Existing `.env` secrets and volumes are preserved.

### Client — Linux Desktop (Rust / Tauri v2) & optional `hypercord-mcp` CLI

```bash
# Desktop client only:
curl -fsSL https://raw.githubusercontent.com/nexxrt/safkjkgfasgfkdjalkaffa/main/scripts/install-client.sh | bash

# Desktop client + hypercord-mcp CLI:
curl -fsSL https://raw.githubusercontent.com/nexxrt/safkjkgfasgfkdjalkaffa/main/scripts/install-client.sh | bash -s -- --mcp
```

### Client — Windows Desktop (.NET 10 / WebView2) & optional `hypercord-mcp.exe`

```powershell
# Desktop client only:
irm https://raw.githubusercontent.com/nexxrt/safkjkgfasgfkdjalkaffa/main/scripts/install-client.ps1 | iex

# Desktop client + hypercord-mcp.exe CLI:
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/nexxrt/safkjkgfasgfkdjalkaffa/main/scripts/install-client.ps1))) -Mcp
```

---

## Project Layout

| Path | Description |
|:---|:---|
| `server/` | Go `1.26.11` backend (`coder/websocket`, `modernc.org/sqlite`, embedded `pion/webrtc` Go-SFU, PQC `crypto/mlkem`, Zero-Knowledge MCP, `cmd/mcp`, `cmd/kanban-bot`). |
| `web/` | Next.js web & PWA client (`web/out` static export, `manifest.webmanifest`, static-only `sw.js`, AudioWorklet RNNoise, Media E2EE worker). |
| `windows/` | Native Windows desktop client (.NET 10, WinForms, WebView2, DPAPI KEK vault, server switcher, tray unread badge, global hotkeys). |
| `linux/` | Native Linux desktop client (**Rust / Tauri v2 / WebKitGTK**, strict `url_policy`, system tray, global shortcuts, server switcher). |
| `android/` | Kotlin Android client (WebView, FCM + Firebase Installation ID, Foreground Call Service + Full-Screen Intent, Keystore AES-256-GCM vault, Share Sheet). |
| `deploy/` | Production Docker Compose, Caddyfile (TLS 1.3 + `X25519MLKEM768` + strict CSP), coturn config, and rollback-safe SSH deploy tooling. |
| `scripts/` | One-line server/client installers, version consistency checker (`version.py`), OCI multi-arch verifier, and CI/CD security gates. |

---

## Features

### Security, Post-Quantum Crypto & Authentication
- **Hybrid Post-Quantum Key Exchange (`hc-seal-v2`):** `X25519 + ML-KEM-1024` (NIST FIPS 203) + `HKDF-SHA-384` + `AES-256-GCM` room-key wrapping.
- **CNSA 2.0-aligned crypto profile v3:** `AES-256-GCM` / `HKDF-SHA-384` alongside backwards-compatible `XChaCha20-Poly1305` (v1/v2) + optional `GODEBUG=fips140=on`.
- **Auth & MFA:** Invite-only signup, Ed25519 challenge-response, RFC 6238 TOTP, single-use TOTP recovery codes, **WebAuthn / Passkeys** (ES256/Ed25519), active device revocation, Safety Numbers, and append-only `audit_logs`.
- **Transport Hardening:** Caddy TLS 1.3 with PQC key exchange (`X25519MLKEM768`), strict CSP, HSTS, and `Permissions-Policy`.

### Chat, Encrypted Search, Files & Kanban v2
- **Chat:** Viewport-accurate read receipts, `@username`/`@all` mentions with per-channel notify modes (`all` / `mentions` / `muted`), per-channel persistent drafts, **E2EE Polls** (`/poll`), **E2EE Threads**, `/todo`, `/silent`, reactions, pins, and zero-layout-shift image attachments.
- **Encrypted Full-History Search:** Local `IndexedDB` search index encrypted with `XChaCha20-Poly1305` derived from your KEK (`HKDF-SHA-256`), filtering by query, channel, author, date range, and attachment type.
- **Resumable File Transfer v3:** 4 MiB independently authenticated chunks, chunk-level resume (`GET /api/files/{upload_id}/status`), live upload/download progress bars, client-side photo compression, and P2P DataChannel v2.
- **Kanban v2:** Comments, subtask checklists, due dates & overdue badges, tags + filters, E2EE file attachments, create-task-from-message action, and clickable `#kanban:<task_id>` deep links.
- **Tamagotchi Server Monitor:** Live Ping RTT, Availability %, and Packet Loss % sparklines; version hard-hat update notifier (yellow → white after update); read-only SSH failed-attempt counter (since boot / total); admin Prometheus `/api/admin/metrics/prometheus`.

### Modular Architecture v2.0 (Core + Built-in & Installable Modules)

The [Stage 0 architecture boundary specification](docs/ARCHITECTURE_BOUNDARIES.md) defines the target ownership and eight acceptance invariants. The current built-ins still have compiled dependencies on Core; the import guard prevents new classified cross-boundary imports while extraction and runtime isolation remain pending.

- **Core:** Text channels, strict 2-party private DMs (`POST /api/channels/dm`), direct 1-on-1 P2P calls, multi-user Go-SFU voice channels, and E2EE file exchange (Server v2/v3 + P2P DataChannel v2).
- **Built-in Modules (toggleable, protected from deletion):** `builtin.whiteboard`, `builtin.kanban`, `builtin.mcp`, and `builtin.tamagotchi`. Disabling a built-in module fail-closes its backend endpoints (`503`) and hides its client surface cleanly.
- **Installable Third-Party Modules (`client` / `server` / `hybrid`):** Versioned manifests (`api_version: "2.0"`), SemVer dependency validation, explicit permission allowlists, isolated server KV (`module_kv`) & client storage, centralized EventBus, and synchronized lifecycle via `/api/modules*` and the in-app **Модули и плагины** dialog.

### Calls, Multi-User Voice Channels & Embedded Go-SFU
- **Discord-Style Voice Channels:** One-click join/switch/leave voice rooms directly under text channels (`Гостиная` seeded by default, 2–10 participants) powered by the embedded Pion Go-SFU (`pion/webrtc/v4`) from participant #1, with live WS presence, speaking indicators, server ACL eviction, client→server `sfu.offer` renegotiation (mid-call cam/screen share), RTCP PLI forwarding, opaque RTP forwarding preserving Media E2EE v4, and dynamic E2EE media key rotation on membership change.
- **Direct 1-on-1 P2P Calls + Single Active Voice Session Rule:** Direct P2P calls (`RTCPeerConnection` + coturn fallback + `RTCDataChannel("files")`) are preserved intact. An incoming P2P call rings without leaving your voice room; accepting it (or placing an outgoing P2P call) cleanly disconnects from the voice room and connects P2P without auto-rejoining on hangup.
- **Audio & Controls:** AudioWorklet spectral/RNNoise noise suppression (`/rnnoise-worklet.js`), configurable Push-to-Talk (PTT) with native desktop global hotkeys, and WebRTC Encoded Transform Media E2EE v4 with live room-key re-keying.

### Zero-Knowledge MCP UX v2 & Event-Driven Bots
- **1-Token E2EE Setup (`hcmcp2_...`):** Only `HYPERCORD_URL` and `HYPERCORD_MCP_KEY` are required; `cmd/mcp` splits the local X25519 seed locally and the server fail-closes (`400`) if a composite key ever leaks over HTTP.
- **Streamable HTTP (`2025-03-26`):** `mcp_whoami`, `#channel` & `@username` resolution, 1-click key/bot setup & connection test in Settings, event-driven WebSocket `kanban-bot`, and slash commands (`/task`, `/kanban`, `/remind`, `/help`).

---

## Local Development

```powershell
# 1. Copy environment config
Copy-Item .env.example .env

# 2. Build static web client
cd web
npm ci
npm run build

# 3. Run Go server (serves web/out on http://localhost:8080)
cd ..\server
go run ./cmd/server
```

### Native Clients

```powershell
# Windows (.NET 10)
dotnet restore windows/HyperCord.csproj -r win-x64 --locked-mode
dotnet publish windows/HyperCord.csproj -c Release -r win-x64 --self-contained true --no-restore -p:PublishSingleFile=true

# Linux (Rust / Tauri v2, on Linux host with libwebkit2gtk-4.1-dev)
cd linux
cargo test --locked
cargo build --release --features tauri-gui --locked

# Android (Kotlin)
cd android
./gradlew --dependency-verification=strict :app:lintDebug :app:testDebugUnitTest :app:assembleDebug --no-daemon
```

---

## Production Deployment

See [`deploy/README.md`](deploy/README.md) for the immutable GHCR rollout architecture, firewall ports (`80/tcp`, `443/tcp`, `3478/tcp+udp`, `5349/tcp`, `49160–49200/udp`), restricted SSH deployment, and backup/rollback recovery.

---

## Testing

```bash
# Go backend (formatting, vet, race tests, E2E)
cd server && gofmt -l . && go vet ./... && go test -race ./...

# Web client (typecheck, Vitest + Media E2EE Node security tests, production build)
cd web && npm ci && npm audit --audit-level=high && npm run typecheck && npm test && npm run build

# Rust Linux desktop client
cd linux && cargo test --locked

# Windows desktop client
dotnet restore windows/HyperCord.Tests/HyperCord.Tests.csproj --locked-mode
dotnet test windows/HyperCord.Tests/HyperCord.Tests.csproj --configuration Release --no-restore

# Android client
cd android && ./gradlew --dependency-verification=strict :app:lintDebug :app:testDebugUnitTest :app:assembleDebug --no-daemon

# Repository & CI/CD invariants
python3 scripts/version.py check
python3 -m unittest discover -s scripts/tests -p 'test_*.py' -v
```

---

## Documentation

| Document | Contents |
|:---|:---|
| [`SPEC.md`](SPEC.md) | Technical architecture, E2EE/PQC/CNSA cryptography, SFU, MCP v2, and API specification. |
| [`docs/CI_CD.md`](docs/CI_CD.md) | Deduplicated CI/CD pipelines, security gates, Linux/Windows/Android/MCP releases, and governance. |
| [`deploy/README.md`](deploy/README.md) | Production Docker Compose, Caddy PQC TLS, coturn, SSH monitoring, and rollback deployment. |
| [`SECURITY.md`](SECURITY.md) | Vulnerability reporting and security boundaries. |
| [`CHANGELOG.md`](CHANGELOG.md) | Release history and engineering notes. |

## Copyright and licensing

[Copyright notice](LICENSE): all rights reserved by the respective rights holders in protected first-party material, subject to applicable law, valid existing grants and GitHub's Terms of Service. Public source availability is not a general permission to redistribute or commercially exploit the software. Separately applicable licences and third-party notices, including the existing Linux crate licence declaration, are not changed by this notice.
