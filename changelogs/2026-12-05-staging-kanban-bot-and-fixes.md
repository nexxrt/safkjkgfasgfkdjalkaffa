# Staging Web Deploy, 4 Kanban Bug Fixes, and Kanban History Bot

## Context

Owner requested:
1. A separate test-production Web frontend on `gazenwagen.nexxrt.com` sharing the backend database with `hc.nexxrt.com`, with a subtle `STAGING` indicator limited to `gazenwagen.nexxrt.com` and a local deploy script for fast pre-merge UI testing.
2. Fixes for the four open Kanban `todo` bugs (`31fef7ce`, `5bccc96b`, `f5acd1fe`, `116c7a30`) deployed to `gazenwagen.nexxrt.com` prior to merging into `main`.
3. A containerized Kanban history bot logging all task transitions (`#kanban-log`, `silent: true`) plus server-side `updated_by`, `kanban_events`, `kanban_list_events`, and `room_keys_list` MCP support.

## Changes

- **Web bug fixes & staging indicator (`web/`):**
  - `31fef7ce`: Prevented stale profile bio/avatar/custom-status/banner settings from leaking across account switches via `web/src/lib/profile-settings.ts` and `SettingsModal.tsx`.
  - `5bccc96b`: Unified composer submission (`web/src/lib/composer-send.ts`, `web/src/app/page.tsx`) so text + pasted image send reliably together, clipboard filenames get safe extensions, WebSocket reconnect wait is deterministic, and failed sends preserve the attachment.
  - `f5acd1fe`: Removed duplicate read-receipt icons on grouped messages using `web/src/lib/message-receipts.ts` and computed group header status via `computeGroupReceiptSeq`.
  - `116c7a30`: Stabilized WebSocket lifecycle with handler refs, backoff reset on open, wake-probe cooldown, higher idle timeouts (`8s` probe / `45s` idle), and a `1500ms` reconnecting banner debounce (`web/src/lib/ws-stability.ts`).
  - Added subtle `STAGING` header badge strictly when `window.location.hostname === "gazenwagen.nexxrt.com"`, optional `identity_pubkey` edit support in `AdminBotsTab.tsx` / `mcp-admin.ts`, and `scripts/deploy-staging-web.ps1`.
- **Server & Kanban History Bot (`server/`, `Dockerfile`, `deploy/kanban-bot/`, `scripts/`):**
  - Added `kanban_events` table, `kanban_tasks.updated_by` migration, and REST/MCP event recording in `server/internal/store/kanban_events.go`, `sqlite.go`, `internal/api/handlers.go`, and `internal/mcp/tools_kanban.go`.
  - Added `kanban_list_events` MCP tool, actor-scoped `room_keys_list` MCP tool (`internal/mcp/tools_chat.go`), and optional `identity_pubkey` update support in `internal/store/mcp_bots.go` & `internal/api/mcp_bots.go`.
  - Implemented `server/cmd/kanban-bot` daemon (`main.go`, `main_test.go`) with E2EE room-key retrieval/decryption, `kanban_list_events` polling with snapshot-diff fallback (`-32601` compatibility on v1.4.0), Russian Markdown history formatting, and idempotent `chat_send_message` with `silent: true`.
  - Added `/app/hypercord-kanban-bot` binary to `Dockerfile`, updated `scripts/verify_oci_platforms.py` & `scripts/tests/test_verify_oci_platforms.py`, and added `deploy/kanban-bot/docker-compose.yml` and `.env.example`.

## Security impact

- `room_keys_list` is restricted to `ScopeChatRead` and returns only wrapped room keys belonging to `actor.UserID`; `kanban_list_events` requires `ScopeKanbanRead`.
- Bot E2EE decryption uses the bot's own local X25519 identity private key inside its container, keeping end-to-end encryption intact.
- Staging Caddy config serves `/opt/hypercord-staging/web` with `X-Robots-Tag: noindex, nofollow`, HSTS, and `X-Frame-Options: DENY` without adding any secrets or raw server IPs to the repository.

## Verification

- `npm run typecheck`: PASS
- `npm test`: Vitest `25` files / `129` tests PASS; Node `security-tests/*.node.mjs` `14/14` PASS
- `npm run build` (`next build --webpack`): PASS
- `gofmt -l .`, `go vet ./...`, `CGO_ENABLED=1 go test -race -count=1 ./cmd/... ./internal/... ./e2e`: PASS (`13` packages)
- `govulncheck ./...`: PASS (`0` vulnerabilities)
- `python -m unittest discover -s scripts/tests`: `67/68` PASS on Windows (only `test_release_image_promotion_e2e_is_required_in_multiarch_ci` in `test_release_automation.py:201` failed because Windows NTFS reports `st_mode & 0o111 == 0`; `test_repository_file_modes.py` PASS)
- Live staging deploy (`scripts/deploy-staging-web.ps1 -SkipBuild`): PASS (`/` HTTP 200, `/healthz` HTTP 200, static JS chunk HTTP 200; `https://hc.nexxrt.com/healthz` HTTP 200)

## Remaining actions

- Owner verification of the 4 fixed Kanban issues on `https://gazenwagen.nexxrt.com`.
- Open and merge PR from `feat/staging-kanban-bot-and-fixes` into `main`, then release via Release Please so `hypercord-server` and `hypercord-kanban-bot` ship together in the versioned container image.
- Provision `#kanban-log` room key for the bot and deploy `deploy/kanban-bot/docker-compose.yml` on the VPS; rotate any credentials pasted during chat setup.
