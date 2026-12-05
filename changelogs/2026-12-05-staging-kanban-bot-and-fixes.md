# Staging Web Deploy, 5 Kanban Bug Fixes, Client Modularization, E2E Suite, and Kanban History Bot

## Context

Owner requested:
1. A separate test-production Web frontend on `gazenwagen.nexxrt.com` sharing the backend database with `hc.nexxrt.com`, with a subtle `STAGING` indicator limited to `gazenwagen.nexxrt.com` and a local deploy script for fast pre-merge UI testing.
2. Fixes for all five Kanban bugs (`31fef7ce`, `5bccc96b`, `f5acd1fe`, `116c7a30`, and `001664f7`) deployed to `gazenwagen.nexxrt.com` before merging into `main`.
3. Implementation of main task `97590a92` (*Клиентская часть*): decomposing and optimizing the `9,061`-line `web/src/app/page.tsx` monolith into modular hooks, components, and libraries with comprehensive E2E coverage before opening a PR for release.
4. A containerized Kanban history bot logging all task transitions (`#kanban-log`, `silent: true`) plus server-side `updated_by`, `kanban_events`, `kanban_list_events`, and `room_keys_list` MCP support.

## Changes

- **Web bug fixes & staging indicator (`web/`):**
  - `31fef7ce`: Prevented stale profile bio/avatar/custom-status/banner settings from leaking across account switches (`web/src/lib/profile-settings.ts`, `SettingsModal.tsx`), plus cleared decrypted image URLs (`web/src/lib/decrypted-image-cache.ts`) and account storage (`web/src/lib/session-cleanup.ts`) on logout/account switch.
  - `5bccc96b`: Unified composer submission (`web/src/lib/composer-send.ts`) so text + pasted image send reliably together, clipboard filenames get safe extensions, and failed sends preserve attachments; added offline outbox queuing in `sendTextMessage`.
  - `f5acd1fe`: Removed duplicate read-receipt icons on grouped messages using `web/src/lib/message-receipts.ts` and `computeGroupReceiptSeq`.
  - `116c7a30`: Stabilized WebSocket lifecycle with handler refs, backoff reset on open, wake-probe cooldown, higher idle timeouts (`8s` probe / `45s` idle), and a `1500ms` reconnecting banner debounce (`web/src/lib/ws-stability.ts`).
  - `001664f7`: Fixed typing indicators by including `channel_id` in outgoing WebSocket `typing` payloads (server `hub.go` enforces `canAccessChannel(c, p.ChannelID)`), guarding `wsRef.current?.send` via `sendWsEvent`, throttling heartbeats, and clearing sender state on `msg.new` / channel change (`web/src/lib/typing-indicator.ts`).
  - Added subtle `STAGING` header badge strictly when `window.location.hostname === "gazenwagen.nexxrt.com"`, optional `identity_pubkey` edit support in `AdminBotsTab.tsx` / `mcp-admin.ts`, and `scripts/deploy-staging-web.ps1`.
- **Client modularization & performance optimization (`97590a92`):**
  - Decomposed `web/src/app/page.tsx` from `9,061` lines down to `1,736` lines (`page-66ca759b775c1f26.js`: `274.4 KB` vs `410.9 KB` initial baseline).
  - Extracted modals and media components (`MediaAttachments`, `MediaTiles`, `TotpResetSetupModal`, `UserProfileModal`, `ChannelSettingsModal`, `MobileMessageSheet`, `MessageContextMenu`) and converted heavy modals, `qrcode`, and admin tabs to dynamic lazy chunks.
  - Isolated high-frequency/hot-path state into `MicLevelButton` (60 FPS `AudioContext`), `CallDurationTimer` (1 Hz interval), `ChatComposer` (drafts/history/paste/typing), `TypingIndicatorBar`, `CallStage`, `AppSidebar`, `ChatHeader`, `FilesPanel`, `MessageRow`, and `useDragResize`.
  - Extracted domain hooks under `web/src/hooks/`: `useAuthSession`, `useCallManager`, `useChatMessages`, `useWebSocketConnection`, `useP2PFileTransfer`, `useTypingIndicator`, `useOutboxAndSync`.
- **Server, Kanban History Bot, and E2E suite (`server/`, `web/`, `.github/workflows/`):**
  - Added `kanban_events` table, `kanban_tasks.updated_by` migration, REST/MCP event recording, `kanban_list_events`, actor-scoped `room_keys_list`, and `PATCH /api/bots/{id}` `identity_pubkey` updates.
  - Implemented `server/cmd/kanban-bot` with E2EE room-key retrieval/decryption, polling + `-once` CLI mode for deterministic batch/test runs, snapshot-diff fallback (`-32601` compatibility on v1.4.0), Russian Markdown history formatting, and idempotent `chat_send_message` with `silent: true`.
  - Added `Dockerfile` multi-binary support (`/app/hypercord-kanban-bot`), `scripts/verify_oci_platforms.py` updates, `deploy/kanban-bot/docker-compose.yml`, and `.env.example`.
  - Added Go E2E tests `TestTypingIndicatorChannelScopedE2E`, `TestWebBuiltBundleServesModularChunksE2E` (`server/e2e/web_e2e_test.go`), and `TestKanbanHistoryBotFullE2E` (`server/e2e/mcp_e2e_test.go`), plus Web client tests `web/src/lib/client-e2e-flows.test.ts` and Firefox harness `web/e2e/client-flows/` wired into `.github/workflows/nightly.yml`.

## Security impact

- `room_keys_list` is restricted to `ScopeChatRead` and returns only wrapped room keys belonging to `actor.UserID` (verified in `TestKanbanHistoryBotFullE2E`).
- `typing` broadcasts are enforced per channel via `canAccessChannel(c, p.ChannelID)` and verified against private-channel leaks in `TestTypingIndicatorChannelScopedE2E`.
- Logout and multi-tab sign-out now revoke and clear decrypted image object URLs (`clearDecryptedImageCache`) and account-scoped storage (`clearSessionClientStorage`).
- Staging Caddy config serves `/opt/hypercord-staging/web` with `X-Robots-Tag: noindex, nofollow`, HSTS, and `X-Frame-Options: DENY` without storing secrets or raw server IPs in Git.

## Verification

- `gofmt -l cmd internal e2e`, `go vet ./...`, `CGO_ENABLED=1 go test -race -count=1 ./cmd/... ./internal/... ./e2e`: PASS (`13` Go packages including `hypercord/server/e2e`)
- `govulncheck ./...`: PASS (`0` vulnerabilities)
- `npm run typecheck` (`tsc --noEmit`): PASS
- `npm test`: Vitest `29` files / `142` tests PASS; Node `security-tests/*.node.mjs` `14/14` PASS
- `npm audit --audit-level=high`: PASS (`0` vulnerabilities)
- `npm run build` (`next build --webpack`): PASS (`page.tsx`: `1,736` lines; `page-66ca759b775c1f26.js`: `274.4 KB` vs `410.9 KB`)
- `npx vite build e2e/client-flows`: PASS (Firefox execution in `web/e2e/client-flows/run-firefox.mjs` requires Nightly Linux runner with `geckodriver`)
- `python -m unittest discover -s scripts/tests -p "test_*.py"`: `67/68` PASS on Windows (only `test_release_image_promotion_e2e_is_required_in_multiarch_ci` in `test_release_automation.py:201` failed due to Windows NTFS `st_mode & 0o111 == 0`)
- `gitleaks dir --no-banner .` and `gitleaks git --no-banner .`: PASS (`0` leaks found across `98` commits)
- Live staging deploy (`scripts/deploy-staging-web.ps1 -SkipBuild`): PASS (`https://gazenwagen.nexxrt.com/` HTTP 200, `/_next/static/chunks/app/page-66ca759b775c1f26.js` HTTP 200, `/healthz` HTTP 200; `https://hc.nexxrt.com/healthz` HTTP 200)

## Remaining actions

- Owner verification of the modular Web client and 5 fixed Kanban bugs on `https://gazenwagen.nexxrt.com`.
- Open and merge PR from `feat/staging-kanban-bot-and-fixes` into `main`, then release via Release Please so `hypercord-server` and `hypercord-kanban-bot` ship together in the versioned container image.
- Provision `#kanban-log` room key for the bot and deploy `deploy/kanban-bot/docker-compose.yml` on the VPS; rotate any credentials pasted during chat setup.
