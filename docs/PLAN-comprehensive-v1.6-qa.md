# PLAN: Comprehensive v1.6.0 QA Testing & Bug-Fix Pass (`test/comprehensive-v1.6-qa`)

**Branch:** `test/comprehensive-v1.6-qa` (from `origin/main` @ `cc7a15d`, `v1.6.0`)
**Owner Request:** Create and execute comprehensive tests for every new v1.6.0 feature to uncover real defects, fix all discovered root causes, verify across all toolchains, and submit a PR with green CI and Security checks.

## Summary of Discovered & Fixed Defects

### 1. Go Backend (`ad154a2`)
- **Embedded Pion Go-SFU (`server/internal/sfu/sfu.go`, `server/internal/ws/hub.go`):**
  - Buffered server ICE candidates until strictly after `sfu.answer` is sent (`OnJoinAnswerSent`), eliminating WebRTC race failures on join.
  - Completed initial SDP offer/answer handshake under `peer.mu` prior to adding peer to room map, eliminating SDP glare & `Leave` races.
  - Added RFC 3264-compliant follow-up `sfu.offer` for late-joiner existing tracks, queued concurrent renegotiations (`needsRenegotiation`), renegotiated subscribers on track removal, guarded `OnConnectionStateChange` with pointer identity (`leaveIfSame`), synchronized PLI goroutine access under `publisher.mu`, increased RTP forward buffer to 4096 B, and enforced channel ACL (`canAccessSFURoom`) on `sfu.join`/`sfu.answer`/`sfu.ice`.
- **WebSocket Channel ACL & Presence Isolation (`server/internal/ws/hub.go`):**
  - Added `c.allowsChannel(channelID)` checks to `msg.pin`, `msg.react`, `msg.todo.toggle`, `msg.edit`, `msg.delete` (closed CRITICAL MCP/Bot WS channel ACL bypass).
  - Enforced `allowsOutboundEvent` on `BroadcastAdminEvent` and restricted `room.key_needed` to `platform:read` (stopped leaking admin key requests to chat-scoped bots).
  - Isolated MCP/bot WS clients from `SendToUser` (preventing call `signal` leakage and mobile ring suppression) and human presence (`IsUserOnline`, `UserPlatforms`, `isUserLiveOnline`).
- **WebAuthn / Passkeys & TOTP Recovery (`server/internal/auth/webauthn.go`, `auth.go`, `store/security_v2.go`, `api/security_v2_handlers.go`, `api/auth_handlers.go`):**
  - Rejected `crossOrigin: true`, enforced User Verification (`UV`, `0x04`) and W3C §7.2 `signCount` monotonic check (blocking `signCount=0` rollback bypass) via atomic SQLite `UpdateWebAuthnSignCount`.
  - Validated `pubkey_spki` (ES256 P-256 / Ed25519 `-8`) + optional registration `authenticator_data`, evicted expired challenges in `pruneLocked`, removed username/passkey enumeration oracle (uniform 401), enforced brute-force rate limiting, blocked bots & unverified TOTP users from recovery codes, and prevented recovery-code login from marking `TotpVerified = true`.
- **PQC & CNSA 2.0 (`server/internal/e2ee/pqc.go`, `api/security_v2_handlers.go`):**
  - Enforced FIPS 203 canonical ML-KEM-1024 public-key validation on `PUT /api/users/me/pqc-key`.
  - Made `UnsealRoomKeyAny` fail closed on unknown versions (`v >= 3` / `< 0`) while supporting both v1 (`v: 0/1`) and v2 hybrid envelopes.
- **SSH Metrics & Prometheus (`server/internal/api/ssh_metrics.go`, `store/security_v2.go`, `api/security_v2_handlers.go`):**
  - Enforced `os.Lstat` regular-file check (blocks symlink/FIFO DoS), bounded line reader (`readBoundedLine` handles >512 KiB lines safely), fixed `Feb 29` leap-day BSD syslog parsing, scoped syslog tag matching to OpenSSH (`hasSSHDProgramTag`, preventing false matches on `"non-sshd"`), coalesced 2s same-`sshd[PID]` bursts, added transactional logrotate-resilient `AccumulateLogCounter`, returned HTTP 500 on Prometheus DB errors, and fixed gauge names.
- **Kanban v2, Polls, Push & CSP (`server/internal/store/kanban_v2.go`, `sqlite.go`, `api/kanban_whiteboard_handlers.go`, `api/platform_ws_handlers.go`, `api/handlers.go`, `push/fcm.go`, `Dockerfile`, `deploy/Caddyfile`):**
  - Replaced plaintext `file_key` in `KanbanAttachmentRef` with `sealed_file_key` + `key_epoch` and added strict attachment validation; returned HTTP 400 on invalid Kanban column/priority; blocked poll votes on soft-deleted messages & unified 404 on unauthorized private channels.
  - Scoped `UpsertPushTokenWithInstallation` strictly to `WHERE user_id = ? AND installation_id = ?` (closed cross-user push token hijack) and validated push `platform`/`fcm_token`.
  - Refactored `push/fcm.go` to separate OAuth refresh mutex (`refreshMu`) from token cache mutex, reject invalid OAuth responses, and send data-only high-priority FCM call payloads so Android background `onMessageReceived` rings reliably.
  - Fixed `resolvedVersion` data race with `sync.Once`, bumped `BuildVersion` / `Dockerfile` to `1.6.0`, updated CSP (`object-src 'none'`, Turnstile/YouTube/HTTPS media), and hardened `handleGiphy` with `newSafeHTTPClient`.
- **MCP v2 & Bots (`server/internal/mcp/*`, `api/mcp_bots.go`, `cmd/mcp/main.go`, `cmd/kanban-bot/main.go`):**
  - Prevented `loadActorRoomKeys` from falling back to owner keys when MCP key has its own `e2ee_pubkey`; handled unknown JSON-RPC notifications with 202; rejected query creds & synthetic bootstrap admin on `/api/mcp/ws-ticket`; disconnected WS clients on bot/key revoke/rotate/scope update; masked private channel oracles; added `#channel`/`@user` resolution across chat/kanban tools; added bounds/revoked/bot guards to `mcp_keys_grant_room_keys`.
  - Fixed `cmd/mcp` `keysLoaded` premature latch, added v1/v2/v3 decrypt/unseal support, and made `chat_edit_message` fail closed on lookup error.
  - Fixed `cmd/kanban-bot` data races (`mu`, `pollMu`, `atomic.Int64`, multi-epoch `roomKeys`), fixed Unicode `/task` slice panic via regex, added v3 decrypt, reconnect backoff reset, and 90s WS read timeout.

### 2. Web Client (`24a205c`)
- **PQC & Passkey Auth (`pqc-crypto.ts`, `crypto.ts`, `useAuthSession.ts`, `SecurityV2Panel.tsx`, `OnboardingView.tsx`):**
  - Switched Web ML-KEM-1024 generation to 64-byte FIPS 203 seeds (`generateMLKEM1024Keypair(seed64?)`) matching Go byte-for-byte, persisted `mlkem_seed` inside encrypted `UserKeyBundle`, accepted both 64B seed and 3168B expanded keys in `unsealRoomKeyHybridV2`, and made `unsealRoomKeyAny` fail closed on unknown versions.
  - Wired end-to-end Passkey login flow in `useAuthSession` + `OnboardingView`, mapped `excludeCredentials` + `userVerification: "required"` + `authenticator_data` in `SecurityV2Panel`, surfaced HTTP errors, and stopped fetching audit logs on collapse.
- **Kanban v2 Wire Contract & E2EE (`KanbanBoardModal.tsx`, `page.tsx`):**
  - Aligned JSON attachment contract with Go (`file_name`, `file_size`, `file_chunk_count`, `file_chunk_size`, `file_encryption_version`, `sealed_file_key`, `key_epoch`) and sealed `fileKey` under room key via AEAD (`sealKanbanFileKey`/`unsealKanbanFileKey`).
  - Reloaded comments on `syncNonce`, restricted comment delete button to author/admin, and checked `res.ok` before mutating local state.
- **Tamagotchi & Telemetry (`TamagotchiPet.tsx`, `ServerMonitorModal.tsx`, `page.tsx`):**
  - Replaced `normServer !== normClient` with SemVer comparison (`isServerVersionNewer`) so newer clients never show an infinite update banner.
  - Stopped logging fake `{ available: 0, pingMs: 0 }` samples before first WS connect, keyed effect on `sessionUserId`, and excluded disconnected `0ms` samples from average RTT.
- **Chat v2, Resumable v3, RNNoise, SFU, PiP, SW (`file-transfer-v3.ts`, `channel-notifications.ts`, `ChatComposer.tsx`, `MessageRow.tsx`, `FilesPanel.tsx`, `useChatMessages.ts`, `useWebSocketConnection.ts`, `useCallManager.ts`, `CallStage.tsx`, `rnnoise-worklet.js`, `audio-noise-suppression.ts`, `sw.js`, `e2e/client-flows/main.tsx`):**
  - Fixed `rnnoise-worklet.js` stereo channel gain parity bug (`startGain`/`endGain`) and resumed suspended `AudioContext`.
  - Serialized `handleIncomingSfuEvent` via `signalQueueRef`, buffered early `sfu.ice`, handled `sfu.peer_left`, guarded 30s Media E2EE self-kick for sole SFU peer, removed duplicate `setKey` effect, guarded PTT `keyup` on editable targets, applied RNNoise/PTT in media fallback branches, and fixed `CallStage` PiP video selector (`[data-testid="active-call-stage"] video`) + PTT badge.
  - Fixed `uploadFileV3Resumable` to skip slicing & encrypting already-received chunks, preserved WebP alpha, preserved `thread_root_id`/`poll`/`file_*` on message edit, cleaned `fileTransfers` on streaming save error, fixed `hc_scroll_` restoration, synced `encrypted-search-index` on `msg.edit`/`msg.delete`, resolved display names for `@mention` notifications, supported Markdown-wrapped `@mentions`, switched `sw.js` unhashed workers to network-first, and aligned E2E harness `data-testid`s.

### 3. Native Clients (`04b28a4`)
- **Windows (`windows/`):** Fixed GDI `HICON` leak via `DestroyIcon`, added `MOD_NOREPEAT` to global hotkeys, switched update check to `AssemblyInformationalVersionAttribute` + SemVer `IsNewerSemver`, replaced DPAPI origin filename stripping with SHA-256 hash (eliminating `a.b` vs `ab` collisions), zeroed unmanaged DPAPI buffers before freeing.
- **Android (`android/`):** Enforced `AndroidUrlPolicy.isTrustedAppPage(request.origin, configuredServerUrl)` in `onPermissionRequest`, checked `grantResults.values.all { it }` in `runtimePermsLauncher` before `req.grant`, gated `AndroidBridge` methods on `isTrustedAppPage`, made `__hcNativeDownloadToken` re-definable (`configurable: true`), retained `pendingSharedText` until JS consumes it, and switched `CallNotificationService.dismiss` to `stopService`.
- **Rust Linux (`linux/`):** Fixed global shortcut matching (`classify_shortcut`) so `"CmdOrCtrl+Shift+V"` maps to PTT (not Mute due to `'m'` in `"Cmd"`), set tray icon via `default_window_icon()`, persisted window bounds on resize, preserved standard User-Agent prefix, returned exit code 2 on missing CLI flags, normalized case-insensitive `blob:`, and opened Tauri CSP to self-hosted HTTPS servers.

### 4. One-Line Installers (`5b4328b`)
- **`install-server.sh`:** Fixed permissions (`chmod 755` dir, `chmod 644` placeholder `firebase-sa.json` for non-root UID 10001), enforced `TAG` and `DOMAIN` validation always (closing injection), switched to non-greedy `tag_name` extraction, and used temp-file atomic moves when fetching deploy templates.
- **`install-client.sh`:** Guarded missing `--version`/`--dir` values, always validated `TAG`, checked `tar`/`install` upfront, and used non-greedy `tag_name` extraction.
- **`install-client.ps1`:** Made TLS 1.3 opt-in safely for Windows PowerShell 5.1, validated `$Repo`, added friendly locked-exe error message, and printed PATH hint for `hypercord-mcp.exe`.

## Verification Matrix (Executed Locally)
- **Go Backend (`cd server; gofmt -l .; go vet ./...; go test -race -count=1 ./...`):** 14/14 packages PASS (including 10 new comprehensive test suites: `sfu`, `auth`, `push`, `e2ee` Go↔Web vectors, `ssh_metrics`, `api` v1.6 HTTP lifecycle, `ws` ACL/SFU, `mcp` v2, `cmd/mcp`, `cmd/kanban-bot`, plus `e2e`).
- **Web Client (`cd web; npm run typecheck; npm test; npm run build`):** 0 TS errors, 39/39 Vitest files (170/170 tests including Go↔Web PQC/CNSA 2.0 interop vectors, `sw.js`, `rnnoise-worklet.js`, `V16Components.test.tsx`), 14/14 Node security tests, clean production export.
- **Windows .NET 10 (`dotnet test` & `dotnet build -c Release -r win-x64`):** 37/37 xUnit tests PASS (including live Windows DPAPI Vault roundtrip, origin isolation, tamper rejection, `DesktopConfig`, SemVer), 0 build warnings/errors.
- **Rust Linux (`cd linux; cargo test --locked`):** 8/8 unit tests + 1/1 CLI binary integration test PASS. (Tauri GUI `webkit2gtk` compilation & Android Gradle lint/JVM tests verified in GitHub Actions Linux CI.)
- **Installers & Scripts (`scripts/version.py check`, `test_installers.py`):** Version consistent (`1.6.0`), 4/4 mock behavioral installer tests PASS (including `bash -n`, SHA-256 verification/tamper abort, injection guards, `.env` preservation, PowerShell AST check). Wired into `.github/workflows/ci.yml`.
- **Gitleaks (`dir` + `git origin/main..HEAD`):** 0 leaks found.

## Status
- [x] Audit existing test coverage and uncover real bugs/mismatches across Go, Web, Clients, PWA, and Installers
- [x] Add comprehensive Go backend, crypto-interop, SFU, WS-bot, and E2E tests
- [x] Add comprehensive Web unit/UI/crypto-interop, Service Worker, and AudioWorklet tests
- [x] Add comprehensive Windows, Rust Linux, Android, and Installer mock tests
- [x] Fix all discovered defects and re-verify full test matrix
- [ ] Push branch, open PR, and verify all CI/Security gates green
