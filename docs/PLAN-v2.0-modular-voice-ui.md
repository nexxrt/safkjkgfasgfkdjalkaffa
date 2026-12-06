# PLAN: HyperCord v2.0 — Modular Architecture, SFU Voice Channels & Template UI Integration

**Branch:** `feat/v2-modular-voice-ui` (created from `origin/main` @ `6eb3c60`, `v1.6.1`)
**Target Release:** `v2.0.0` (via Release Please Conventional Commit major bump + `BEGIN_COMMIT_OVERRIDE`)
**Design Source of Truth:** `c:\Users\admin\Downloads\hypercord-template.html` (embedded Geist 1.9.2 WOFF2, `.shell` 4-column Team/Focus/Tabs layout, Studio satin-glass dialogs, monochrome controls, inline + draggable magnetic PiP calls, Discord-style voice rooms, plugins rail/catalog, winter seasonal effect, silent-send bell animation, send-flight animation).

---

## 1. Owner Goal & Acceptance Criteria

1. **Modular Architecture (Core + Built-in & Installable Modules):**
   - Clear separation between **Core** (Text channels & DMs, Direct P2P 1-on-1 calls, Multi-user SFU voice channels, E2EE File exchange v2/v3 + P2P) and **Modules**.
   - **Built-in Modules** (preinstalled, enabled by default, toggleable disable/enable, protected against accidental deletion):
     - `builtin.whiteboard` (Hybrid: `/api/whiteboard`, WS `wb.*`, Whiteboard UI)
     - `builtin.kanban` (Hybrid: `/api/kanban*`, WS `kanban.updated`, Kanban UI + message context action + `#kanban:` links)
     - `builtin.mcp` (Hybrid: `/mcp`, `/api/admin/mcp-keys*`, `/api/bots*`, `/api/mcp/ws-ticket`, Admin UI; 100% existing MCP tools preserved with zero manual `roomkey`/`key_epoch` required in normal flows)
     - `builtin.tamagotchi` (Hybrid: server telemetry/SSH/version monitor extension + Tamagotchi pet & ServerMonitor charts)
   - **Installable Modules:** Full install, update, enable, disable, settings, isolated KV storage, and uninstall lifecycle supporting **3 kinds**: `client`, `server`, and `hybrid` (single logical entity with unified manifest, version, dependencies, permissions, settings, and synchronized lifecycle).
   - **Contracts & Safety:** Versioned manifest (`api_version: "2.0"`), SemVer dependency checks, permission-gated Core API access, centralized EventBus (server + client), isolated module state (`module_kv` + client namespace), server-side validation, graceful error isolation.
2. **Voice Communication (P2P Preserved + Multi-User Go-SFU Voice Channels):**
   - **Direct P2P 1-on-1 calls preserved** with zero regressions (ringing, `RTCPeerConnection`, coturn fallback, Media E2EE v4, P2P `RTCDataChannel("files")`).
   - **Discord-style Voice Channels** directly beneath text channels: 1-click join/switch/leave, up to 10 simultaneous participants via Pion Go-SFU from participant #1 (no mesh→SFU switch mid-call), live WebSocket presence (`voice.snapshot`, `voice.join`, `voice.leave`, `voice.state`, `voice.room_update`), speaking indicator, mute/deafen/camera/screen-share indicators, server-side ACL enforcement (`CanUserAccessChannel`).
   - **SFU Hardening:** Client-initiated renegotiation (`sfu.offer` → `sfu.answer`) for mid-call camera/screen-share toggle & ICE restart; subscriber RTCP PLI/FIR forwarding to publishers; structured track/stream metadata; opaque RTP forwarding preserving Media E2EE v4; per-room dynamic E2EE media key rotation on membership changes (`voice.key_dist` with grace window on join & immediate revocation on leave; fixes mid-call `e2ee-worker.js` `reportedFirstFrame` timer bug!).
   - **Single Active Session Rule:** Incoming P2P call while in a voice channel rings without disconnecting the room; accepting an incoming P2P call (or placing an outgoing P2P call) cleanly disconnects from the voice room, notifies the user, and connects P2P; ending P2P does not auto-rejoin the voice room.
3. **Faithful HTML Template Integration (`hypercord-template.html`):**
   - Exact preservation of original CSS rules, Geist 1.9.2 WOFF2 fonts, SVG symbol sprite, geometry, colors, shadows, blur/satin-glass etching, scrollbars, animations (silent-send mask, send-flight ghost, dialog resize, winter snow/frost, draggable magnetic PiP), and responsive breakpoints.
   - Zero demo data or dead handlers: every button, dialog, rail icon, channel, DM, voice room, plugin catalog entry, file manager item, search hit, command palette item, GIF picker, context menu, and P2P transfer connects to live HyperCord APIs/WS/E2EE.
4. **Live Kanban Reconciliation (5 Open `todo` Tasks):**
   - `7552281d` — SSH auth.log counter mount & unprivileged host counter support in `deploy/` + `ssh_metrics.go`.
   - `198899c6` — Message delivery false-failed bug (`useOutboxAndSync.ts` / `useWebSocketConnection.ts` reconciliation + ack race fix).
   - `24826b50` — Soundpad silent bug (`hub.go` `"soundpad"` missing in `fx.trigger` switch + unlocked WebAudio `AudioContext.resume()`).
   - `01ac3235` — Comprehensive Shared Media Player tests (Go API/WS + Web).
   - `0d28d0fc` — Drag-and-drop internal chat image re-upload bug (`draggable={false}` + internal drag guard).
   - Plus sync v2.0 milestone tasks on Kanban and update statuses accurately as each completes.
5. **Comprehensive Testing & Verification:**
   - Unit + integration tests for Modular Architecture (`client`, `server`, `hybrid`, dependencies, permissions, version mismatch, isolation, restart persistence, built-in delete protection).
   - Go `-race` tests + Real multi-client Pion WebRTC SFU load & E2E tests (2, 4, 6, 10 participants, multi-room isolation, bidirectional audio + VP8 video/screen share, opaque E2EE payload verification on server, mid-call join/leave, disconnect/reconnect, synthetic latency/jitter/packet-loss, SFU restart recovery, concurrent P2P + SFU, CPU/RAM/throughput/latency/loss/jitter report).
   - Real headless browser (Edge/Chromium CDP with fake media streams & WebRTC) multi-client E2E tests against live Go server + existing Firefox harnesses.
   - Automated visual comparison (screenshots + DOM/computed-style checks at Desktop 1440×900, Laptop 1024×768, Mobile 390×844) against `hypercord-template.html`.
   - Regression tests across Text, DMs, P2P calls, Files, Whiteboard, Kanban, MCP, Tamagotchi, Shared Media, Soundpad, Auth, Windows `.NET`, Linux `Rust/Tauri`.
6. **Release 2.0:**
   - All CI (`CI / quality-gate`) and Security (`Security / security-gate`) checks green on PR with `feat(v2)!: ...` + `BEGIN_COMMIT_OVERRIDE` block.
   - Release Please generates `chore(main): release 2.0.0`, verifies checks, tags `v2.0.0`, runs `release.yml`, and verifies release artifacts & upgrade path.

---

## 2. Compatibility & Risk Analysis

| Area | Risk | Mitigation |
| :--- | :--- | :--- |
| SQLite upgrade from v1.6.1 | Existing `channels` lack `kind`, `max_participants`, `dm_peer_key`; missing `modules`, `module_kv` tables | Idempotent `CREATE TABLE IF NOT EXISTS` + column-checked `ALTER TABLE` migrations; seed default voice channel only if no voice channels exist; preserve all existing text channels, messages, room keys, kanban, whiteboard, MCP keys, bots. |
| MCP Server zero-manual-crypto | Migrating MCP into `builtin.mcp` could disrupt `/mcp` routes or `cmd/mcp` E2EE flow | Keep `/mcp`, `/api/admin/mcp-keys*`, `/api/bots*`, `/api/mcp/ws-ticket` exact paths & JSON-RPC schemas; gate only by `modules.IsEnabled("builtin.mcp")`; keep `hcmcp2_` automatic multi-epoch key cache in `cmd/mcp`. |
| Media E2EE v4 mid-call rotation | Existing `e2ee-worker.js` drops frames on rotation and fails 30s timer (`reportedFirstFrame` never reset) | Add grace-window previous key slot (immediate wipe on `revokeOldKeys` when a member leaves) and reset `reportedFirstFrame` per `requestId`; keep wire format v4 100% compatible with `security-tests/e2ee-worker.node.mjs`. |
| SFU renegotiation & video recovery | Missing client→server `sfu.offer` breaks mid-call camera/screen toggle; missing RTCP PLI forwarding breaks late-joiner/loss recovery | Implement `sfu.Manager.HandleOffer` with glare-safe signaling state handling + subscriber→publisher PLI forwarding + client `sfu.offer` in `useCallManager`. |
| Template CSS vs Tailwind v4 | Tailwind Preflight resets could alter exact template spacing, fonts, or dialog styling | Load `hypercord-template.css` after Tailwind or isolate template styles with exact specificity; verify computed metrics & screenshots side-by-side against original `hypercord-template.html`. |
| Native WebView shells (Windows/Android/Linux) | Native JS bridges (`__hcNative*`, `AndroidBridge`, `window.chrome.webview`, `window.__TAURI__`) must remain intact | Keep all existing hooks (`useAuthSession`, `useWebSocketConnection`, `useCallManager`, `useChatMessages`, `useP2PFileTransfer`) wired to the template UI shell so every native bridge continues working seamlessly. |

---

## 3. Execution Phases & Status

- [x] **Phase 0 — Discovery, Kanban Audit & Branch Setup:** Audited backend, SFU, web hooks/components, `hypercord-template.html`, CI/CD, and live Kanban (5 open bugs found); created `feat/v2-modular-voice-ui` from `origin/main`.
- [x] **Phase 1 — Modular Architecture (Go Core + Module Registry + Built-in Migration + Client Runtime):**
  - `server/internal/modules/` (`manifest.go`, `eventbus.go`, `builtins.go`, `registry.go`, `registry_test.go`).
  - `server/internal/store/modules.go` + idempotent SQLite migrations (`modules`, `module_kv`, `channels.kind/max_participants/dm_peer_key`, default `voice-general` room, strict 2-party DM ACLs).
  - `server/internal/api/modules_handlers.go` + 503 gating for `builtin.whiteboard`, `builtin.kanban`, `builtin.mcp`, SSRF-safe webhook caller, isolated KV & EventBus.
  - `server/cmd/mcp/main.go`: hides low-level crypto fields when E2EE is active; all 62 MCP tools preserved without manual `room_key`/`key_epoch`.
  - `web/src/modules/` (`contracts.ts`, `event-bus.ts`, `registry.ts`, `registry.test.ts`).
- [x] **Phase 2 — Voice Channels, Hardened Go-SFU, Media E2EE Key Rotation & 5 Kanban Fixes:**
  - `server/internal/sfu/sfu.go`: pre-allocated cap checks, `JoinWithLimit`, glare-safe client→server `HandleOffer`, rate-limited RTCP PLI/FIR forwarding, `sfu.track_meta`, eviction/shutdown cleanup, optional UDP/NAT settings.
  - `server/internal/ws/voice.go` & `hub.go`: authoritative `voiceRooms`, `voice.snapshot/join/leave/state/speaking/key_dist/evicted`, `sfu.offer`, ACL eviction, disconnect cleanup; fixed `fx.trigger` `"soundpad"` (`24826b50`).
  - `server/internal/api/room_chat_handlers.go` & `ssh_metrics.go`: voice channels CRUD, `/api/voice/rooms`, `/api/channels/dm`, readable regular-file SSH probe + JSON fallback + `deploy/docker-compose.yml` read-only `/host-log` mount (`7552281d`).
  - `web/public/e2ee-worker.js`, `useCallManager.ts`, `useOutboxAndSync.ts`, `useChatMessages.ts`, `useWebSocketConnection.ts`, `soundpad-effects.ts`, `drag-drop-guard.ts`: dynamic voice E2EE key rotation (`graceMs` on join, immediate revocation on leave, per-`requestId` `firstFrameTransformed`), Single Active Voice Session Rule, outbox false-fail reconciliation (`198899c6`), AudioContext unlock (`24826b50`), internal image drag guard (`0d28d0fc`), Shared Media Player comprehensive tests (`01ac3235`).
- [x] **Phase 3 — Faithful HTML Template UI Integration (`hypercord-template.html`):**
  - Extracted exact Geist 1.9.2 WOFF2 fonts (`web/public/fonts/`) & verbatim CSS (`web/src/styles/hypercord-template.css`).
  - Built `web/src/components/template/` (`TemplateIcons.tsx`, `TemplateAvatar.tsx`, `TemplateCallSurface.tsx`, `TemplateDialogs.tsx`, `TemplateWorkspace.tsx`, `TemplateWorkspace.test.tsx`) and wired `web/src/app/page.tsx` + `layout.tsx` + `globals.css` with zero demo data and 100% live HyperCord Core + Modules + Voice + P2P bindings.
- [x] **Phase 4 — Comprehensive Testing (Unit, Integration, Real Multi-Client SFU Load, Browser E2E, Visual Diff, Regression):**
  - Go `-race -count=1`: 15/15 packages PASS (including `sfu_load_e2e_test.go` for 2/4/6/10 peers + chaos + concurrent P2P+SFU, and `modules_voice_media_test.go`).
  - Web: `npm audit --audit-level=high` (0 vulnerabilities), `tsc --noEmit` (0 errors), 42/42 Vitest files (178/178 tests), 15/15 `e2ee-worker.node.mjs` security tests, `next build --webpack` PASS.
  - Headless Edge CDP 2-browser E2E + automated visual parity audit vs `hypercord-template.html`: 100% computed CSS parity across all layout regions, zero page/console errors, live 2-browser Go-SFU RTP exchange & Single Active Voice Session Rule verified; full report in `docs/TESTING-v2.0-SFU-AND-QA.md`.
  - Windows `.NET`: locked restore + 37/37 Release tests PASS; Python CI metadata scripts + `version.py check` verified.
- [ ] **Phase 5 — Docs, Kanban Sync, PR & Release v2.0.0:**
  - Documentation updated (`SPEC.md`, `README.md`, `deploy/README.md`, `docs/TESTING-v2.0-SFU-AND-QA.md`, `docs/PLAN-v2.0-modular-voice-ui.md`).
  - Next: sync live Kanban statuses, commit cleanly, open PR with `feat(v2)!: ...` + `BEGIN_COMMIT_OVERRIDE`, pass `CI / quality-gate` + `Security / security-gate`, merge, and complete Release Please `v2.0.0`.
