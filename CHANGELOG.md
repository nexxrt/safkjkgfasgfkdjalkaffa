# Changelog

Legal maintenance: [Copyright notice](changelogs/2026-12-12-copyright-notice.md) (no product release or licence change).

Architecture maintenance: [Stage 0 boundary specification and import guard](changelogs/2026-12-07-architecture-boundaries-stage0.md) (no product release).

## [2.4.0](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v2.3.0...v2.4.0) (2026-12-08)


### Features

* **core:** refactor server authority validation and cleanup processes ([#73](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/73)) ([76848bf](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/76848bf74b8d9346eb2fbc2f917a657d5cb54b04))

## [2.3.0](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v2.2.1...v2.3.0) (2026-12-07)


### Features

* **core:** harden E2EE/P2P CVEs, granular permissions, removable Soundpad & local plugins, and UX fixes ([#68](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/68)) ([48b8976](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/48b8976ffe941268c190606c892c427c047afb81))

## [2.2.1](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v2.2.0...v2.2.1) (2026-12-07)


### Bug Fixes

* **voice:** direct SFU UDP/TCP mux, Media E2EE sync and 4 Kanban UI fixes ([#66](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/66)) ([cbb1cfc](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/cbb1cfca52d49db8659706f8f52000cd5dabe3e6))

## [2.2.0](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v2.1.0...v2.2.0) (2026-12-07)


### Features

* **calls:** add uncropped video, telemetry HUD, in-call settings, P2P speaking, and hideable PiP ([#63](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/63)) ([4be4e60](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/4be4e6002d7a2bfbc6835fd067d3a48f429e0025))
* **chat:** instant scroll restore, cross-channel files, presence dots and strict DND ([#64](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/64)) ([d8f241c](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/d8f241c27ad2b6e545b7a4465f36c54a3e04938e))
* **modules:** dynamic server/WS module bindings, builtin.soundpad, Graphite modals and auto-save Settings ([#65](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/65)) ([9ed7c5a](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/9ed7c5adc66bf358c4da5ea9fe323ecbd763ef90))


### Bug Fixes

* **calls:** fix P2P call-waiting, DM logs, auto-E2EE accept, and duplicate-device eviction ([#62](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/62)) ([cf4efdb](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/cf4efdb72e9bb0bc58470294063bca86efb0f7d9))
* **voice:** fix Go-SFU voice transport, TURN failover, and Media E2EE watchdog ([#60](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/60)) ([407cb5e](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/407cb5eb2852809eebaba4b3543af381896793f6))

## [2.1.0](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v2.0.0...v2.1.0) (2026-12-07)


### Features

* **modules:** harden module runtime, built-in adapters, shared Kanban slice, and events API ([#59](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/59)) ([7188fcf](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/7188fcf3dbc324782f5fd39ba72010748a54bc3e))
* **ui:** achieve v14 resizable layout, unified Graphite dialogs, and full context menus ([#58](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/58)) ([861d12f](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/861d12f5c2aedb0bb0d85f9df2d304882283f07d))


### Bug Fixes

* **security:** harden module ACLs, atomic KV quotas, and MCP boundaries ([#55](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/55)) ([c34e45c](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/c34e45cae021961efe820375e9c6d33c0024508b))
* **voice:** fix SFU audio/E2EE, group P2P files, and core chat UX ([#57](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/57)) ([5eef98c](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/5eef98c6bb9bb5b0603d62e60bb246a22a621e2e))

## [2.0.0](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v1.6.1...v2.0.0) (2026-12-06)


### ⚠ BREAKING CHANGES

* **v2:** Introduces HyperCord v2.0 modular Core/Modules architecture (API v2.0), multi-user Go-SFU voice channels with dynamic Media E2EE rotation, strict 2-party private DMs, and full template UI integration.

### Features

* **v2:** modular architecture, SFU voice channels, and template UI integration ([3998978](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/39989789da17d7beb5b051f4c2d869548fa53035))

## [1.6.1](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v1.6.0...v1.6.1) (2026-12-06)


### Bug Fixes

* **qa:** comprehensive v1.6.0 test suite and security/stability fixes ([#50](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/50)) ([663eb76](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/663eb76ab61c14fbf1725e3b22ce0c026c424ad2))

## [1.6.0](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v1.5.0...v1.6.0) (2026-12-06)


### Features

* **v2:** zero-knowledge MCP v2, PQC ML-KEM-1024/CNSA 2.0, Go-SFU, Rust Linux client, and Kanban v2 ([#47](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/47)) ([e21a31d](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/e21a31dbf7f9daa778ce9f9effa2e47d12f35263))

## 2026-12-06 — HyperCord v2 Roadmap (PQC/CNSA, MCP UX v2, Go-SFU, Rust Linux Client, Kanban & Chat v2)

- **MCP UX v2 & Event-Driven Bots:** 1-token Zero-Knowledge composite keys (`hcmcp2_...`), multi-epoch `room_keys_list` cache in `cmd/mcp`, Streamable HTTP `2025-03-26`, `mcp_whoami`, `#channel`/`@username` resolution, 1-click auto-E2EE wizard in Web Settings, WebSocket-first `kanban-bot` with slash commands (`/task`, `/kanban`, `/remind`, `/help`), and modular decomposition of `server/internal/api/handlers.go`.
- **Security, Post-Quantum & Compliance:** Hybrid `X25519 + ML-KEM-1024` (FIPS 203 `hc-seal-v2`), CNSA 2.0 `AES-256-GCM` / `HKDF-SHA-384` message envelope v3, TLS 1.3 `X25519MLKEM768` + strict CSP in Caddy & Go, WebAuthn/Passkeys (ES256/Ed25519), single-use TOTP recovery codes, append-only `audit_logs`, Prometheus `/api/admin/metrics/prometheus`, and `GODEBUG=fips140=on` reporting.
- **Tamagotchi & Live Kanban Tasks:** Live Ping RTT, Availability %, and Packet Loss % SVG charts; version hard-hat update indicator (`92ef7dde`); read-only failed SSH attempt counter (`7552281d`); viewport-only read receipts (`001664f7`); real file upload/download progress bars (`9400c21e`).
- **Chat, Encrypted Search, Files v3 & Kanban v2:** Local `IndexedDB` encrypted full-history search (`XChaCha20-Poly1305` from `HKDF(KEK)`), E2EE Polls, E2EE Threads, `@mentions` + per-channel notify modes/drafts, resumable file upload v3 (`GET /api/files/{upload_id}/status`), client-side image compression + dimensions metadata, Kanban comments/checklists/due dates/tags/E2EE attachments/`#kanban:` deep links.
- **Calls & Embedded Go-SFU:** AudioWorklet spectral/RNNoise noise suppression, Push-to-Talk (PTT) with native desktop global hotkeys, Media E2EE v4 live key rotation, and embedded `pion/webrtc/v4` Go-SFU for 5–10 participant E2EE rooms.
- **Native Clients & PWA:** Upgraded Windows (.NET 10/WebView2: server switcher, DPAPI KEK vault, saved bounds, tray unread badge, global hotkeys, update verifier), Android (Foreground Call Service + Full-Screen Intent, Keystore AES-256-GCM vault, Share Sheet, configurable server URL, Firebase Installation ID push contract), new **Rust / Tauri v2 Linux desktop client (`linux/`)**, and static-only PWA offline shell (`manifest.webmanifest` + `sw.js`).
- **CI/CD & One-Line Installers:** Eliminated all 5 workflow duplicates across `ci.yml`, `security.yml`, and `nightly.yml`; added Rust Linux CI/release + cross-platform `hypercord-mcp` CLI releases + optional Windows Authenticode signing + `FuzzParseRPCRequest` nightly fuzzing; added HTTPS + SHA-256 one-line installers (`scripts/install-server.sh`, `scripts/install-client.sh`, `scripts/install-client.ps1`).

## [1.5.0](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v1.4.0...v1.5.0) (2026-12-05)


### Features

* **web/kanban:** modularize web client, fix 5 kanban bugs, and add kanban history bot ([#45](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/45)) ([22ae22b](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/22ae22be8eccc3934cb069c054ca80242eca064d))

## [1.4.0](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v1.3.0...v1.4.0) (2026-11-30)


### Features

* **security:** manage active device sessions ([#38](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/38)) ([8f5b783](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/8f5b783b8dc91b5f24210d693beece6f044d0976))

## [1.3.0](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v1.2.0...v1.3.0) (2026-11-30)


### Features

* **web:** improve call diagnostics UX ([#37](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/37)) ([c4da189](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/c4da1891b27cbebff422d6998043b07cec3851f4))

## [1.2.0](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v1.1.1...v1.2.0) (2026-11-30)


### Features

* **ui:** show installed version in tamagotchi monitor ([#33](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/33)) ([6601685](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/6601685bc1447bb3a25a41a93e810ab361b6d14a))

## 2026-11-30 — Nightly browser E2E

- Added the existing Firefox P2P, media, server-file-transfer and chat-virtualization scenarios to nightly Web regression. Ubuntu-hosted runners provide Firefox and geckodriver; the workflow verifies both and adds no duplicate browser installation.
- Preserved existing Web tests, typecheck and dependency audit; expanded the Web job timeout to 45 minutes and bounded the browser E2E step to 20 minutes. Local Web validation passed: 107 Vitest tests, 14 Node security tests, typecheck, npm audit (0 vulnerabilities), and all four Firefox E2E scenarios.
- Corrected the three pinned `softprops/action-gh-release` version comments to `v3.0.4`, matching their verified immutable commit SHA without changing the pins.

## [1.1.1](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/compare/v1.1.0...v1.1.1) (2026-11-29)


### Bug Fixes

* **deploy:** enable safe immutable production rollouts ([#24](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/24)) ([312eae9](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/312eae9cec5b78d8f1ced09b845f37bf70e3f625))
* **release:** accept GitHub Actions app identity ([#26](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/issues/26)) ([049a8a5](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/commit/049a8a5bab3923232231ad7d6643f82588f02d92))

## 2026-11-29 — Automated SemVer release management

- Added Release Please with a `1.1.0` bootstrap baseline, Conventional Commit PR-title enforcement (including `[no-release]` maintenance titles), automatic version/CHANGELOG Release PRs and synchronized version manifest.
- Added a serialized release manager that runs CI/Security on the exact Release PR head, creates draft version tags and explicitly dispatches the release pipeline without relying on GITHUB_TOKEN push-event chaining.
- Changed GHCR publication to scan a unique candidate digest on both architectures before promoting that exact digest to version and commit tags without overwriting an existing immutable tag; versioned GitHub Releases retain Release Please-generated notes.
- Disabled shared Gradle caches for signed release builds and added a digest-pinned local-registry E2E for candidate promotion, retry reuse and atomic immutable-tag conflict handling.
- Made pull-request events the canonical feature-branch CI/Security trigger, avoiding duplicate push/PR check runs and redundant Android/CodeQL dependency downloads.
- Enforced squash-only merges and GitHub Actions-origin required checks; corrected maintenance-title policy so build-only changes cannot silently create PATCH releases while breaking maintenance changes still trigger MAJOR.
- Kept the manual version override capable of repairing drift in Release Please/version mirrors instead of refusing to run when a mirror is already inconsistent.
- Matched the GHCR image namespace to the personal repository owner and linked the image to the source repository through OCI metadata.
- Allowed the restricted production SSH command to accept the exact `[bot]` actor suffix used by GitHub Actions workflow dispatches.
- Isolated private GHCR credentials to a temporary Docker config, mounted read-only into Trivy for remote digest scans, and removed after the job.
- Full details and owner prerequisites: [`changelogs/2026-11-29-automated-semver-releases.md`](changelogs/2026-11-29-automated-semver-releases.md).

## 2026-11-29 — AndroidX dependency-lock regression after AppCompat 1.8.0

- Dependabot PR #18 updated AppCompat to 1.8.0 but dropped AGP 9.5 runtime lock entries for `kotlin-stdlib-common:2.2.10`, breaking Android CI and Java/Kotlin CodeQL with `LockOutOfDateException`.
- Restored the three required runtime configurations, added a regression test to the required CI job, and added 12 SHA-256 verification records for the new AndroidX dependency graph. All 12 were independently checked against Google Maven / Maven Central sidecars.
- Clean strict Android lint, 15 JVM tests, Debug and unsigned Release builds passed locally. Python tests 33/33; pinned Trivy scan 0 High/Critical.
- Follow-up: [PR #21](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/pull/21). Fresh hosted CI and Security checks must pass before merge. Details: [`changelogs/2026-11-29-android-lockfile-regression.md`](changelogs/2026-11-29-android-lockfile-regression.md).

## 2026-11-29 — Voice call ICE restart recovery

- Prevented ICE recovery from being abandoned when a restart timer overlaps an SDP renegotiation or the signaling WebSocket is temporarily unavailable; restart attempts now defer/retry and unsent local offers are rolled back.
- Added deterministic ICE/SDP race regression tests. See [`changelogs/2026-11-29-voice-call-ice-restart.md`](changelogs/2026-11-29-voice-call-ice-restart.md).
## 2026-11-29 — Android AGP 9.5 build and dependency security

- Migrated the Android build to Gradle 9.9.2 and AGP 9.5.3 built-in Kotlin; removed the redundant Kotlin Android plugin and legacy `kotlinOptions` DSL.
- Fixed the Trivy findings in the build-only Android lint toolchain: Guava `33.7.2-jre` (CVE-2026-102554) and Bouncy Castle `1.85` (CVE-2026-8763, CVE-2026-13506). Dependency locks and strict SHA-256 verification remain enforced.
- Verified the new artifact checksums against Maven repository sidecars and reran the pinned Trivy source scan: zero High/Critical findings.
- Local strict Android lint, 15 JVM tests, Debug build and unsigned Release assembly passed. Python 32/32, Go race/vet, Web 103/103 Vitest + 14/14 Node security tests, npm audit, typecheck, production build and server E2E also passed.
- PR #14 was merged at its earlier head (`e6bdd43`) while the Security gate was failing; follow-up PR [#19](https://github.com/nexxrt/safkjkgfasgfkdjalkaffa/pull/19) fixed the Trivy findings and was merged as `efc54aa` after CI, Security and post-merge checks passed. The later AppCompat 1.8.0 lockfile regression is tracked separately above. Details: [`changelogs/2026-11-29-android-agp-9.5-security.md`](changelogs/2026-11-29-android-agp-9.5-security.md).

## 2026-11-29 — WebSocket fan-out and FCM queue measurements

- Added repeatable Go benchmarks for 10/100/1000-client broadcast fan-out, 10/100/1000-device user rooms, slow consumers and bounded FCM/job queue behavior.
- Added deterministic benchmark assertions for exactly 128 accepted queue slots and one rejected overflow, plus in-flight worker cancellation.
- Local measurements are recorded with environment details and remain distinct from production-scale load; no sharding or delivery retries were implemented.
- See [`changelogs/2026-11-29-websocket-fcm-measurements.md`](changelogs/2026-11-29-websocket-fcm-measurements.md) and [`docs/PLAN-measurement-first-followup.md`](docs/PLAN-measurement-first-followup.md).

## 2026-11-29 — Web and SQLite performance/reliability

- Memoized derived chat/member maps and channel views, deferred local search work, and replaced full-array sorting for incoming messages with ordered insertion.
- Added bounded exponential jitter to WebSocket reconnects, made status polling single-flight and visibility-aware, canceled stale Giphy requests, memoized rich-message rendering, and revoke pasted-image preview URLs when replaced or dismissed.
- Added a `(channel_id, seq)` history index and migrate away the redundant sequence-only index; a regression test checks the SQLite query plan and upgrade path.
- Chat history now uses a bounded sliding window (500 messages per channel, 2,000 total) with older and newer cursor paging; server `after_seq` paging stays channel-ACL-scoped. A focused hook owns the bounded message cache.
- Browser file-v2 chunk encryption and decryption now run in a dedicated module worker using transferable buffers; at most two workers run and eight requests may wait. XChaCha packet format and AAD remain unchanged.
- Extracted memoized message-body and reaction components, plus tested message content parsing and scroll-anchor capture/restore. Actual list virtualization remains deferred because of dynamic decrypted-media heights and existing element-based jump/anchor behavior; see the detailed performance changelog.
- History page loads now merge already-ordered messages instead of sorting the complete state, and ACK sequence updates preserve that order. Hub broadcasts snapshot client pointers under the hub lock and send after releasing it; a per-client send/close guard preserves channel-close safety.
- Replaced per-token push goroutines with a cancellable four-worker FCM queue (128 queued jobs); queue saturation drops best-effort notifications with an explicit warning. FCM OAuth and send requests now honor worker cancellation.
- Follow-up verification: 103 Vitest tests, 14 Node security tests, Web typecheck/build, `go test -race -count=1 ./...`, `go vet ./...`, and `git diff --check` passed. Details and remaining work: [`changelogs/2026-11-29-performance-reliability.md`](changelogs/2026-11-29-performance-reliability.md).

## 2026-11-29 — Admin UI for MCP Keys and Chatbots

- Added an **Администрирование** section inside `SettingsModal` (visible only when `role === "admin"`) plus a quick shield entry button next to Settings in the sidebar:
  - **MCP-ключи** (`web/src/components/AdminMcpKeysTab.tsx`): list active/revoked/expired keys (`GET /api/admin/mcp-keys`), issue keys with owner selection, role-aware presets (`readonly`, `kanban`, `bot`, `operator`, `admin`), granular scopes with admin-only privilege guards, optional channel restrictions, expiration, in-memory one-time secret reveal with copyable `curl` / PowerShell / `hypercord-mcp` config snippets, and two-step revocation (`DELETE /api/admin/mcp-keys/{id}`).
  - **Чат-боты** (`web/src/components/AdminBotsTab.tsx`): create, edit, enable/disable, rotate keys, and delete chatbots (`/api/bots*`), plus one-click client-side E2EE room-key sealing (`sealRoomKey` -> `POST /api/room/keys`) so bots can decrypt chat when configured with `HYPERCORD_ROOM_KEY`.
- Added `BOT` badges and bot-safe UI behavior (hiding human voice/video call buttons and TOTP reset controls for bots) in `web/src/app/page.tsx`.
- Extracted shared types, preset/scope parity, and payload validation into `web/src/lib/mcp-admin.ts` with Vitest coverage in `web/src/lib/mcp-admin.test.ts`. See [`changelogs/2026-11-29-mcp-admin-ui.md`](changelogs/2026-11-29-mcp-admin-ui.md).


## 2026-11-28 — Scoped MCP Server, Kanban Hardening, and Chatbots

- Added a key-authenticated, scope-enforced MCP server exposed both over Streamable HTTP (`POST /mcp`) in `hypercord-server` and via the upgraded `stdio` client (`server/cmd/mcp`, packaged into `Dockerfile`).
- Added `mcp_api_keys` (SHA-256 hashed keys, prefixes, presets/scopes, channel restrictions, expiration, revocation, cascade revocation on user/bot disable) and admin REST endpoints (`/api/admin/mcp-keys`).
- Hardened Kanban REST and MCP management (`GetKanbanTask`, true partial `PATCH`, `404` on missing tasks, active assignee validation, full CRUD + move/assign/filter tools with real-time `kanban.updated` WS events).
- Added full platform MCP management for users, devices, channels, E2EE chat (with optional local client-side E2EE encryption/decryption in `cmd/mcp` via `internal/e2ee`), chatbots (`bots` table, separate `MAX_BOTS` quota, key rotation, room-key grants, login rejection on human auth endpoints), whiteboard, files, soundpad, and runtime diagnostics.
- Added comprehensive unit, security/negative, regression, concurrency, fuzz, and E2E tests (`internal/e2ee`, `internal/mcp`, `cmd/mcp`, `internal/store`, `internal/api`, `e2e/mcp_e2e_test.go`). See [`changelogs/2026-11-28-mcp-server.md`](changelogs/2026-11-28-mcp-server.md).


## 2026-11-28 — CI executable modes and Noble v2 compatibility

- Restored Git executable mode (`100755`) for `android/gradlew` and `deploy/remote-deploy.sh`; both Android build jobs and deployment regression tests execute these entrypoints directly.
- Added a CI regression test that checks both the Git index mode and the checked-out executable bit, preventing this class of failure from returning silently.
- Migrated `@noble/ciphers`, `@noble/curves` and `@noble/hashes` to 2.4.0 and updated subpath imports to the explicit `.js` exports required by Noble v2.
- Preserved the existing XChaCha20-Poly1305 and HKDF-SHA-256 wire formats; the existing cross-client ciphertext and derived-key vectors remain unchanged and pass.
- Optimized multi-platform Docker builds: Node static assets are built on the native build platform and Go server/MCP binaries are cross-compiled with explicit target OS/architecture, avoiding heavy ARM64 QEMU builds.
- Extended the OCI verifier to inspect the image configs and actual ELF machine IDs for both Go executables on every required platform; added regressions for wrong/missing binaries and mismatched platform metadata.

## 2026-11-28 — CI/CD alignment with the maintained product architecture

- Commit 4b52bf8 intentionally removed the unused Flutter client, its native Linux WebRTC test harness, the duplicate server/Dockerfile, and the root docker-compose.yml. The maintained build inputs are the Next.js Web client, Android WebView shell, .NET/WebView2 Windows wrapper, root Dockerfile, and deploy/docker-compose.yml.
- The original CI, nightly, release, versioning and Dependabot configuration still referenced deleted paths. The canonical version check failed on the missing server/Dockerfile; the Flutter jobs and release packaging also pointed to the deleted client directory.
- Removed those stale jobs, artifacts, release alias and dependency-update entries. Version validation now checks the maintained root image and Web/Android/.NET metadata; version advancement no longer requires the retired Flutter manifest.
- Updated AGENTS.md, README and CI/CD guidance so future contributors are directed to the maintained Web, Android and .NET clients instead of the deleted Flutter tree.
- Hardened the production server container with dropped capabilities, no-new-privileges and a bounded noexec/nosuid temporary filesystem; CI now runs the real image with the same restrictions and asserts them at runtime.
- Flutter/native WebRTC test results recorded in earlier entries remain historical validation of the retired implementation. They are not current-main test results and are not counted as active product gates.


## 2026-11-28 — Shared-media upload and storage hardening

- Enforced private-channel ACLs for shared-media state, upload, download and WebSocket synchronization; internal media URLs are accepted only when the stored media belongs to the same channel and is unexpired.
- Moved upload channel scope into the request URL so the server can authorize before parsing/spooling multipart bodies. Added a four-upload global concurrency limit, strict request/file size bounds, multipart temp-file cleanup on parser errors and an explicit `Retry-After` response when capacity is full.
- Shared-media bytes now count toward the same global storage quota as encrypted file blobs, with per-user byte/item quotas enforced atomically in SQLite.
- Expired media cleanup now removes the file before deleting its metadata; filesystem failures retain the expired record so a later cleanup pass can retry instead of orphaning the file.
- Integrated the latest mainline Soundpad revert, Whiteboard reconnect resync and ping-aware media drift correction while retaining channel-scoped media upload behavior.
- Isolated `wb.cursor`/`typing` traffic into a separate 32-token burst / 10-per-second drop-only budget so ephemeral floods cannot starve the normal 160-token / 20-per-second control-message budget. Malformed JSON frames consume the normal budget rather than bypassing it.
- Added real WebSocket regressions: a 320-frame cursor flood does not disconnect a following ping/pong control exchange; malformed-frame floods are closed with policy-violation status.
- Added regression coverage for unauthorized multipart uploads not creating temp files, missing/ambiguous channel scope, concurrent upload rejection, cross-channel media references, URL validation, quotas, cleanup retries and invalid paths.
- Verification on the integrated branch: Go race suite (10 packages), `go vet`, module verification, govulncheck (0 findings), Web Vitest 77/77, media-worker Node tests 14/14, TypeScript, Next.js production build, and Firefox P2P/media/server-file E2E all passed.
- Android Gradle validation remains blocked because `/usr/lib/android-sdk` contains only `platform-tools`; no SDK platform/build-tools are installed. Firefox media E2E exercised 720p30 capture / 540p receive, not 4K120–240. Current WebRTC voice uses lossy Opus; lossless call audio is not implemented.

## 2026-11-28 — P2P DataChannel backpressure

- Extracted the native DataChannel drain loop into a shared production helper used by WebRtcService and the native E2E harness; added 7 deterministic regression tests for queue drain, cancellation, closure, idle timeout and invalid buffer state.
- Flutter suite passes 80/80; native Linux WebRTC E2E passes three consecutive 32 MiB authenticated transfers. Loopback did not saturate the buffer (`backpressureWaits=0`), so real constrained-network saturation remains an explicit test gate.

## 2026-11-28 — Android native download bridge security

- Replaced the unauthenticated Android file-save bridge with a trusted-origin + 256-bit capability-token gate; validate canonical Base64 and enforce a 16 MiB native limit before decode.
- Hardened MediaStore writes with filename/MIME sanitization, pending-row publication, rollback on failure and decoded-buffer zeroization. Web uses native save only when the new capability is present and probes actual file-share support before selecting the larger share path.
- Added Kotlin policy/URL regression tests (8/8 pass). Full Android Gradle lint/unit/APK validation remains blocked on this host because the Android SDK platform/build-tools are not installed.

## 2026-11-28 — Channel ACL, WebSocket and media security hardening (integration branch)

- Merged the six latest `origin/main` commits into the feature branch without rewriting history; preserved the existing P2P/file-transfer work and integrated the team's session, device, TOTP, FCM and offline-call changes.
- Made channel message operations and history/sync reads enforce ACLs in the same SQLite transaction; malformed access lists fail closed. Name-only channel updates no longer read/rewrite stale ACL snapshots. Removed the unscoped message insert API.
- Scoped channel message, read-receipt, typing, whiteboard, effect and media broadcasts to authorized members. Key-needed workflow events are admin-only; signal and file P2P requests have no global fallback.
- Added strict shared-media URL validation: HTTPS, exact YouTube hosts/video IDs or supported audio extensions only; block local hostnames, literal IP/numeric-IP targets and userinfo. DNS resolution and redirect destinations for arbitrary direct-audio hosts are not pinned; DNS-rebinding/redirect-to-private-address remains a residual risk. Removed wildcard YouTube `postMessage` origins.
- Capped pending offline call signaling at 16 entries per user, 256 globally, 16 MiB serialized bytes, 68 KiB per entry and 60 seconds; deduplicate by call ID, sender device and sequence; reclaim capacity on expiry/cancel/delivery.
- Added negative/regression coverage for private-channel fanout, invalid media URLs, local-network targets, malformed ACLs, concurrent channel-name/ACL behavior and pending-signal resource exhaustion.
- Integrated local gates: Go race/vet/govulncheck, Web 77/77 plus 14 media-worker tests, TypeScript/production build, Firefox P2P/media/file E2E, Flutter 73/73 and Web release build, native Linux WebRTC 32 MiB/683 authenticated frames, both Docker image builds, pinned Trivy scans (0 CRITICAL/HIGH) and read-only container smoke.
- Limitations remain explicit: native loopback did not saturate DataChannel backpressure; Firefox media E2E is 720p30/540p receive, not 4K120–240; current WebRTC voice uses lossy Opus, not lossless PCM. Android and Flutter Windows native runtime gates were not run on this host.
- GitHub Actions are blocked before runner assignment by the organization's `$0.00` Actions budget. This exact head has no hosted CI/Security result. No remote `main` merge or production deployment was performed.

## 2026-11-28 — P2P and media reliability hardening (working branch; not yet merged)

- Added versioned P2P file-transfer protocol v2 across Web and Flutter: explicit receiver consent, HKDF-derived XChaCha20-Poly1305 chunks, transfer-ID/offset AAD, 4,096-entry replay protection, 8 incoming offers per 60 seconds, strict size/order checks, bounded queues, backpressure, cancellation and completion acknowledgements. Replay caches reset on room-key/epoch rotation but preserve history across logout and same-key updates.
- Added server-mediated file-transfer v2 across Web and Flutter: bounded per-chunk XChaCha20-Poly1305, sequential streaming uploads, authenticated streaming downloads, staged native publication, bounded browser Blob fallback, strict UUID/metadata validation, pre-allocation checks and cancellation of unused response streams. Flutter file API responses are capped at 64 KiB and download requests are lazy/cancellable. Legacy v1 is read-only and capped at 256 MiB.
- Added correlated WebSocket commit acknowledgements for `msg.send`; exact retries are idempotent, conflicting message-ID reuse is rejected, and storage/transport uncertainty preserves attachment blobs rather than deleting potentially referenced data.
- Tightened P2P chunk framing to exact 48 KiB non-final frames and aligned offsets; added shared complete-frame cross-client vectors and native Linux WebRTC DataChannel E2E (32 MiB, 683 authenticated SCTP frames).
- Hardened filenames and download writes against traversal, bidi spoofing, reserved device names and accidental overwrite; added best-effort plaintext/key zeroization.
- Hardened WebRTC media E2EE codec negotiation: VP8 plus available RTX/FEC repair codecs on sender and receiver transceivers, including receive-only video paths; unsupported codecs fail closed.
- Fixed Flutter native capture constraints that were effectively requesting 640×480@24 because the pinned plugin ignores maxWidth/maxHeight-only maps; requested camera/screen dimensions and FPS are now passed explicitly and bounded. macOS screen capture remains source-resolution-limited by the plugin.
- Flutter rejects unsupported/malformed media-E2EE offers and answers without terminating unrelated active calls.
- Added Web/Flutter cryptographic interoperability vectors and real Firefox RTCPeerConnection E2E for P2P transfer and encoded audio/video E2EE.
- Current local gates: Web typecheck, 72 Web unit/integration tests, 14 media-worker security tests, Next.js production build, Firefox file/P2P/media E2E, 73 Flutter tests, Flutter analyze with 9 info-only diagnostics, Flutter Web release build, 32 MiB native Linux WebRTC DataChannel E2E, Go race tests/vet, actionlint, ShellCheck, npm audit (0 high vulnerabilities) and Gitleaks (0 findings). Android/Windows full builds are delegated to the GitHub CI matrix; local Android SDK licenses are not accepted and no Windows build host is available. Hardware/network 4K120–240 and lossless audio are not yet verified or provided by the current standard codec path.
- GitHub Free governance limitation: this private organization repository has no enforceable branch protection; GitHub requires Team/Enterprise for enforcement. No paid upgrade will be made. Branch merge remains pending full diff review and an owner-approved policy for the remote check/branch-protection gap.
- Work ledger: [`docs/PLAN-media-reliability-20261128.md`](docs/PLAN-media-reliability-20261128.md).

## 2026-11-27 — CI/CD and security hardening

- Added canonical `VERSION` metadata (`1.1.0`) with a CI consistency gate across Flutter, Web, Android, .NET and OCI image labels; stable release tags must match `vVERSION`.
- Versioned releases now include the complete Flutter Windows client ZIP in addition to the existing WebView2 wrapper and Android client; publishing waits for the multi-platform image scan.

- Added PR/main CI, security analysis, nightly fuzz/regression and version-tag release workflows.
- Removed automatic Debug APK publication and split release permissions from build permissions.
- Added Go, Web, Flutter, Android, Windows, server E2E and Docker validation jobs.
- Added Gitleaks, govulncheck, npm audit, digest-pinned Trivy 0.76.2 (including development/build dependencies), CodeQL with a blocking High/Critical SARIF gate, zizmor and actionlint checks, plus Dependabot and CycloneDX SBOM output.
- Upgraded Go to 1.26.11, Next.js to 16.4.6 and the Windows wrapper to .NET 10 LTS; added dependency locks and Gradle verification metadata.
- Removed the hard-coded Giphy API key and fixed exact-origin validation in both Windows and Android WebViews.
- Patched Kotlin build-tool BouncyCastle dependencies to 1.85; added ten Android notification and URL-policy unit tests.
- Added cryptographic, TOTP and Windows URL-policy regression tests.
- Added release checksums, Android signing support, public artifact provenance and commit-aligned rolling release aliases.
- Full details: [`changelogs/2026-11-27-ci-cd-hardening.md`](changelogs/2026-11-27-ci-cd-hardening.md).

### Deployment automation

- Added GHCR release-image publication after CI/Security, immutable digest deployment, restricted SSH forced command, offline data-volume backups, health checks and automatic previous-image rollback. Production deployment remains disabled until the protected GitHub Environment and server bootstrap are configured.
- Corrected `/healthz` to return HTTP 503 when the SQLite query fails; added regression tests and Docker Compose healthcheck.
- Tightened production rollback to immutable GHCR digests, fail-closed volume discovery, retention-safe backups, and a repository-level deployment switch; added regression coverage for data-volume mismatch and Docker inventory failures.
- Merged the expanded root `AGENTS.md` engineering policy into `main` with owner approval; the follow-up adds the reusable OCI verifier to its project map.
- The release workflow now builds and scans both amd64 and arm64 images under one immutable multi-platform digest; local QEMU/Buildx output and nested OCI index validation passed.

### Verification results

- Local Go, Web, Flutter Web, Android, Windows, Docker and security checks passed. Web tests: 9/9; Flutter unit tests: 1/1; Android JVM tests: 10/10; Windows URL policy tests: 32/32; SARIF gate tests: 6/6. Flutter Windows x64 and the full feature-branch GitHub CI/Security workflows later passed (CI 10/10; Security 9/9).
- Pinned Go, Node, Alpine, Caddy and coturn Docker images to verified OCI digests; Dependabot tracks Dockerfiles in / and /server plus the Compose manifest in /deploy.
- Added a host-side deployment lock and partial-stop rollback protection; corrected recursive OCI index validation for real amd64/arm64 multi-platform builds.

- Corrected invalid Gradle Actions paths in CI/Security/Nightly/Release, resolved the ShellCheck blocker in the Docker smoke test, and extracted recursive OCI platform validation into a tested script (10 OCI verifier tests).
- Changed the /deploy Dependabot entry from docker to docker-compose after the first real Dependabot run confirmed it only searched for a Dockerfile; root and server Dockerfile updates remain on docker.
- Feature-branch CI and Security both passed on commit 297981f (CI 10/10; Security 9/9), including ARM64/AMD64 OCI build and all CodeQL gates. PR #28 was later opened manually; its PR-triggered jobs currently fail before runner assignment and have not executed tests.
- Hardened the reusable OCI verifier against malformed root/index/descriptor/platform structures and oversized index payloads; the combined Python suite now has 16 passing tests.
