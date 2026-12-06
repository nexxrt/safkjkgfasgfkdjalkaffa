# PLAN: HyperCord v2 Roadmap & Live Kanban Backlog (`feat/hypercord-v2-roadmap`)

**Branch:** `feat/hypercord-v2-roadmap` (from `origin/main` @ `726ba93`, `v1.5.0`)
**Owner Approval:** 2026-12-06 — Approved Phases 1–6 (Rust/Tauri Linux desktop client, start with Phase 1 + CI/CD cleanup) + all 4 active Kanban tasks.

## Scope

### Approved Roadmap Items
- **Phase 1 — MCP UX v2, Event-Driven WS Bots, Slash-Commands & `handlers.go` Refactor** *(items 1, 7, 9, 18)*:
  - Zero-Knowledge 1-token E2EE MCP keys (`hcmcp2_<id>_<auth>.<x25519_seed>`), `mcp_key_room_keys` table, per-key `e2ee_pubkey`, fail-closed rejection (`400` + audit) if `hcmcp2_` sent over HTTP.
  - Fix `tools_bots.go` random discarded X25519 private key bug (`has_client_e2ee_key`), auto-generate X25519 + auto-grant all room epochs in browser UI on key/bot creation & room-key rotation.
  - Upgrade `server/cmd/mcp` to 2-var config (`HYPERCORD_URL` + `HYPERCORD_MCP_KEY`/`HYPERCORD_MCP_API_KEY`/`HYPERCORD_TOKEN` + `--url`/`--key`), local split of `hcmcp2_`, multi-epoch `room_keys_list` cache + rotation auto-refresh, auto `sender_device_id`, accurate `chat_edit_message` epoch/AAD preservation, dynamic `tools/list` schema rewrite (`text` + `channel`).
  - Server MCP: `mcp_whoami`, `#channel-name` & `@username` resolution, Streamable HTTP `2025-03-26` negotiation (backwards compatible with `2024-11-05`), improved error hints.
  - Web UI connection wizard in `AdminMcpKeysTab` & `AdminBotsTab` (Direct HTTP, Local E2EE stdio, Kanban Bot, cURL + live «Проверить подключение» button).
  - Event-driven WebSocket subscription for bots (`/ws` via MCP key ticket `POST /api/ws-ticket` with scope/channel ACL enforcement) + upgrade `kanban-bot` to WS-first with fallback polling + slash-commands (`/task`, `/remind`, `/deploy`, `/help`) autocomplete & bot routing.
  - Decompose `server/internal/api/handlers.go` (3086 lines) into cohesive domain files (`auth.go`, `chat.go`, `files.go`, `kanban.go`, `room.go`, `admin.go`, `ws_handler.go`, `status.go`) without breaking any routes or contracts.

- **Phase 2 — Security Hardening, PQC/CNSA 2.0 Crypto, Passkeys, Safety Numbers, Tamagotchi & 2 Kanban Tasks** *(items 3, 5, 14 + PCI/PQC/CNSA + Kanban `92ef7dde` & `7552281d`)*:
  - Strict CSP + TLS 1.3 hardening in Caddyfile & server middleware; unified append-only `audit_logs` table for auth/admin/MCP actions; TOTP one-time recovery codes (hashed, single-use, self-service enrollment + login fallback).
  - Hybrid Post-Quantum Cryptography (`X25519 + ML-KEM-1024`, FIPS 203 via Go 1.26 `crypto/mlkem` + Web `@noble/post-quantum`) for `sealRoomKey` v2 (`hc-seal-v2`) + `HKDF-SHA-384/512` + CNSA 2.0-aligned `AES-256-GCM` crypto profile v3 (backwards-compatible read of v1/v2 epochs) + PQC TLS (`X25519MLKEM768`) + optional `GODEBUG=fips140=on`.
  - WebAuthn / Passkeys registration & assertion login flow (backwards-compatible alongside TOTP).
  - Safety Numbers (6×5 digits) + `key_epoch` rotation history UI + Admin Server Health & Prometheus `/metrics` (admin/internal gated).
  - **Tamagotchi upgrades (item 14 + Kanban `92ef7dde` + Kanban `7552281d`):**
    - Real-time Ping (ms), Availability (%), and Packet Loss (%) sparkline/SVG charts in Tamagotchi monitor modal.
    - **Kanban `92ef7dde` (Актуальная версия):** Compare running web client version vs server `version` from `/healthz`/`/api/status`; if outdated, show yellow hard-hat on Tamagotchi + update notification banner with 1-click reload; after updating, render white hard-hat.
    - **Kanban `7552281d` (Счётчик SSH):** Parse/report failed SSH auth attempts (since server boot & total) in server status (safe read-only parser of mounted host auth log / journald counter env path, zero privilege escalation, fail-safe `0`/unavailable indicator) and display in Tamagotchi monitor.

- **Phase 3 — Chat, E2EE Search, Kanban Extensions, File Transfer v3 & 2 Kanban Tasks** *(items 8, 10, 12, 13, 19 + Kanban `001664f7` & `9400c21e`)*:
  - **Kanban `001664f7` (БАГ с отображением прочитанного сообщения):** Only send read receipts (`msg.ack` read) for messages physically visible inside the scroll viewport (`IntersectionObserver` + document visible + focused) — never mark unread newer messages as read while user is scrolled up reading old history.
  - **Kanban `9400c21e` (Фича со статусом скачивания файла):** Real upload & download progress bar, byte counters, speed/status indicator, and cancel/retry state directly on chat file cards & `FilesPanel`.
  - Chat: `@username` / `@all` mentions with highlight & notification rules, per-channel notification mute (`all` / `mentions` / `muted`), per-channel persistent drafts, E2EE Polls (inside E2EE message envelope + encrypted vote aggregation), Threads (`thread_root_id` + thread drawer), attachment `width`/`height` E2EE metadata + true virtualization in `VirtualizedMessageList`.
  - Encrypted client-side full-history search (`IndexedDB` encrypted with session/KEK-derived key + filters by author, date range, channel, attachment type).
  - Kanban extensions: comments, subtask checklists, due dates + reminder notifications, tags/labels + filters, E2EE file attachments on cards, «Создать задачу из сообщения» context action, deep links `#kanban:<task_id>` from `kanban-bot` messages.
  - Resumable File Transfer v3 (chunk-level resume via `GET /api/files/{id}/status` + P2P v3 resume offset negotiation) + client-side image compression before mobile/chat upload.

- **Phase 4 — Next-Gen Calls & Embedded Go-SFU** *(items 11, 16)*:
  - AudioWorklet RNNoise/spectral noise suppression toggle + Push-to-Talk (PTT) with configurable keybind.
  - WebRTC Encoded Transform / Insertable Streams Media E2EE derived from `room_key` + `epoch` (`hc_med01:3`).
  - Embedded Go-SFU (`pion/webrtc`) for 5–10 participant calls with automatic P2P Mesh → SFU escalation while preserving end-to-end encrypted media frames.

- **Phase 5 — Native Clients: Windows, Android, Rust Linux Desktop & PWA** *(items 5, 6, 15, 17)*:
  - **Windows (`windows/`):** Configurable server URL & profile switcher (Prod/Staging/Custom), DPAPI-protected local KEK unlock bridge, persisted window bounds, tray unread badge, global hotkeys (Mute / PTT), GitHub Releases auto-update check with `SHA256SUMS` verification, optional Authenticode signing support in CI/Release.
  - **Android (`android/`):** Native incoming call `Foreground Service` + `Full-Screen Intent` (`ConnectionService`), `Android Keystore + BiometricPrompt` KEK bridge, `ACTION_SEND` Share Sheet integration, configurable server URL, Firebase Installation ID push contract migration across Android + server + DB.
  - **Rust Linux Desktop (`linux/`):** Tauri v2 + WebKitGTK native wrapper with strict origin policy (matching Windows/Android `UrlPolicy` tests), system tray, desktop notifications, global shortcuts, server URL switcher, `.AppImage` + `.deb` packaging + Rust unit tests.
  - **PWA (`web/`):** `manifest.webmanifest`, service worker offline shell (caching static assets only, strictly `network-only` for `/api/*` and `/mcp` with zero key/ciphertext caching).

- **Phase 6 — CI/CD Deduplication & Hardening, Linux/MCP Releases, One-Line Installers & Full Docs Sync**:
  - Eliminate all 5 verified CI/CD workflow duplicates (`npm audit`, Android CodeQL double lint/test, Python unittest double run, double Docker build, Nightly dupes + add `FuzzParseRPCRequest`).
  - Pin Go security tools (`actionlint`, `gitleaks`, `govulncheck`) cleanly; add Rust Linux desktop build/test/CodeQL/release job + cross-platform `hypercord-mcp` (`win-x64`, `linux-amd64`, `linux-arm64`, `darwin-arm64`) release binaries + Authenticode hook.
  - Enable/verify `main` branch protection & `sha_pinning_required` (where GitHub token permits; record exact state if blocked by permissions).
  - Standalone HTTPS-only SHA-256-verified one-line installers:
    - Server: `scripts/install-server.sh`
    - Client: `scripts/install-client.sh` (Linux) & `scripts/install-client.ps1` (Windows)
  - Full documentation synchronization: `SPEC.md`, `README.md`, `docs/CI_CD.md`, `deploy/README.md`, `CHANGELOG.md`.

### Out of Scope (Explicitly Rejected by Owner)
- Swagger / OpenAPI (item 2)
- Automated SQLite/blobs off-site backups (item 4)
- Voice messages (item 8 partial)
- Whiteboard changes (item 12 partial — already complete)
- Localization RU/EN & themes (item 20)

## Live Kanban Tasks Incorporated
- [x] `001664f7-0f8f-4e55-a9f3-e625390888cd` — БАГ с отображением прочитанного сообщения (viewport-aware read receipts)
- [x] `9400c21e-3e16-4f84-bbcc-5f266f6f1c96` — Фича со статусом скачивания файла (upload/download progress indicator)
- [x] `92ef7dde-833e-4796-b281-2a61277170fb` — Фича с актуальной версией (желтая каска на тамагочи + уведомление при обновлении сервера, белая после обновления)
- [x] `7552281d-e1dc-4e06-8589-13fda66aeb1a` — Фича со счётчиком неудачных попыток SSH в тамагочи (с запуска сервера / всего)

## Phase Progress
- [x] Step 0: Audit git state, toolchains, Kanban tasks, compliance, and CI/CD; create `feat/hypercord-v2-roadmap` from `origin/main`
- [x] Phase 1: MCP UX v2, WS bots, slash-commands, and `handlers.go` refactor
- [x] Phase 2: Security hardening, PQC/CNSA crypto, Passkeys, Safety Numbers, Tamagotchi charts/hard-hat/SSH counter
- [x] Phase 3: Chat features, viewport read receipts, file progress, E2EE search, Kanban extensions, File v3
- [x] Phase 4: Next-gen calls (RNNoise, PTT, Media E2EE) & embedded Go-SFU
- [x] Phase 5: Windows, Android, Rust Linux Desktop (Tauri v2), and PWA
- [x] Phase 6: CI/CD cleanup, Linux & MCP releases, one-line installers, and docs sync

## Verification Summary (2026-12-06)
- **Go backend & E2E:** `gofmt -l .` clean, `go vet ./...` clean, `go test -race -count=1 ./cmd/... ./internal/... ./e2e` — all 14 packages PASS; `cmd/server`, `cmd/mcp`, `cmd/kanban-bot` build cleanly.
- **Web client:** `npm audit --audit-level=high` (0 vulnerabilities), `npm run typecheck` PASS, `npm test` PASS (37/37 Vitest files / 158 tests + 14/14 Node Media E2EE security tests), `npm run build` PASS.
- **Windows desktop (.NET 10):** locked restore, Release build (0 warnings), `dotnet test` PASS (34/34), self-contained `win-x64` publish PASS.
- **Linux desktop (Rust / Tauri v2):** `cargo test --locked` (6/6 PASS), `cargo check --features tauri-gui --locked` (0 warnings), `cargo test --features tauri-gui --locked` (6/6 PASS).
- **Installers & CI metadata:** `scripts/version.py check` PASS (`1.5.0`), `bash -n` PASS on `scripts/install-server.sh` & `scripts/install-client.sh`, PowerShell AST parse PASS on `scripts/install-client.ps1`, Python CI test suite 67/68 PASS on Windows NTFS (1 pre-existing NTFS POSIX `+x` check on untouched `scripts/tests/e2e/release-image-promotion.sh`).
- **Kanban:** All 4 remote Kanban tasks moved from `todo` → `review`.
- **Requires Linux CI runner to complete final verification:** Docker multi-arch build/compose/Trivy/ShellCheck container, Android strict Gradle verification (`verification-metadata.xml` Linux `aapt2`), Linux WebKitGTK `--features tauri-gui` link, and Firefox nightly WebRTC/E2EE suite.
