# PLAN: HyperCord v2.2 — Kanban Roadmap & Production Remediation

**Base:** `origin/main` @ `87410e7e6a6909afa2b9d218cfcad6ffc581347b` (`v2.1.0`)
**Source:** 14 active `todo` tasks in HyperCord Kanban board (`https://hc.nexxrt.com`)

## Architectural Decisions
1. **SFU Transport (`A1`):** Works out-of-the-box on existing production container rollouts using `BundlePolicyMaxBundle`, IPv4 UDP/TCP network types, buffered client `sfu.ice`, TURN UDP+TCP+TLS relay (preserving coturn `49160-49200`), plus optional `SFU_UDP_PORT` (`ICEUDPMux`) & `SFU_TURN_HOST` for direct single-port deployments.
2. **Cross-Channel File Manager (`A2`):** Add backwards-compatible `has_file INTEGER NOT NULL DEFAULT 0` expand-only migration on `messages` (100% zero-knowledge — no filenames/keys on server) + ACL-verified `GET /api/messages/files` endpoint (plus legacy fallback scan for pre-v2.2 file messages).
3. **Kanban Sync (`A3`):** Move tasks `todo` → `in_progress` when starting each PR and → `done` with commit/PR verification notes upon merge to `main`.

---

## PR 1 — `fix/v2.2-sfu-voice-transport-and-e2ee` (MERGED — PR #60 @ `407cb5e`)
- [x] `871098ee`: Fix Go-SFU voice silence, `sfu peer not found in room`, and 30s E2EE disconnect:
  - `server/internal/sfu/sfu.go`: `BundlePolicyMaxBundle`, `NetworkTypeUDP4`/`TCP4`, optional `SFU_UDP_PORT` (`ICEUDPMux`), structured ICE logging, 8s grace window on `PeerConnectionStateFailed` before eviction + `sfu.rejoin_required` + `OnPeerRemoved` hook.
  - `server/internal/ws/hub.go`: Guard `unregister` SFU/voice teardown behind `wasCurrent` (fixing WS reconnect race) + nil-safe `c.Conn.Close`; emit `sfu.rejoin_required` on `ErrPeerMissing` in `sfu.offer`; include `media_e2ee` on `VoiceParticipant`.
  - `server/internal/api/handlers.go` & `config.go`: `SFU_TURN_HOST` + separate UDP/TCP TURN entries + `turns:` TLS fallback in `buildSFUICEServers()`.
  - `web/src/hooks/useCallManager.ts`, `useWebSocketConnection.ts`, `sfu-client.ts`: Buffer client `sfu.ice` until `sfu.answer`; stop `currentRoomKey` effect from clobbering active `hc_voice_media_e2ee`; arm 30s E2EE watchdog only after ICE `connected`/`completed` via pure tested policy; auto-rejoin on `sfu.rejoin_required` / WS reconnect; E2EE room mismatch warning.
  - `web/src/components/template/TemplateCallSurface.tsx` & `TemplateWorkspace.tsx`: `RemoteAudioElement` `track.onunmute` play retry + `setSinkId(audioOutputId)`.
  - `deploy/docker-compose.yml`, `.env.example`, `deploy/README.md`: Add `extra_hosts` & document `SFU_UDP_PORT` / `SFU_TURN_HOST`.
  - Verified: full Go `-race` suite (incl. new `sfu_transport_test.go`, `voice_reconnect_test.go`, updated `sfu_ice_test.go`), Web typecheck + 197 Vitest + 15 E2EE security tests + prod build, live 2-browser Edge SFU plain + Mute/Deafen + SFU Media E2EE v4 (6.5s+ post-grace) audible 440Hz/880Hz FFT E2E.

## PR 2 — `fix/v2.2-p2p-call-scenarios-and-e2ee-accept` (MERGED — PR #62 @ `cf4efdb`)
- [x] `300a5cb3`: Route P2P call-ended system notification (`📞CALL:::`) strictly to the peer DM channel via `POST /api/channels/dm` (never `#general`).
- [x] `4a54cb7a`: Offer one-click accept (`"Принять (включить E2EE)"`) with automatic Media E2EE v4 enablement when receiving an encrypted call while local `mediaE2EE=false` (when browser supports Encoded Transform).
- [x] `280da1f5`: Proper 2nd incoming call handling while already in a P2P call (accept switches cleanly; reject keeps current call alive; removed silent `extraPeersRef` auto-merge and cross-call E2EE drop), multi-step ICE/connectionstate reconnect + one-click reconnect banner on drop, and duplicate same-user device eviction in both SFU (`RemoveUserInRoomExcept` + `voice.evicted` across rooms) and P2P (`call.claimed` + `to_device_id` pinning + `answered_elsewhere`).

## PR 3 — `feat/v2.2-active-call-hud-settings-and-hideable-pip` (MERGED — PR #63 @ `4be4e60`)
- [x] `aab75257`: Uncropped video/screenshare (`object-fit: contain` + `#121216` stage), responsive SFU video tiles (`has-video` 16:9), keep local cam visible alongside remote video/screenshare, multi-stream P2P video tiles, live telemetry HUD (RTT, packet loss, outbound/inbound bitrate, FPS, resolution, codec) visible to both broadcasters & viewers, inline in-call settings popover (mic/cam/speaker devices, screen/cam resolution, FPS, bitrate, per-stream volume), and P2P local & remote speaking indicators.
- [x] `8fc82acd`: Hideable PiP active call collapsed into a persistent top status bar (`#call-hidden-bar` with speaking pulse, timer, E2EE, click-to-jump to call chat, mute, hangup, expand PIP); stays hidden across chat switches without popping back open; keeps remote audio alive.

## PR 4 — `feat/v2.2-chat-ux-files-presence-and-dnd` (MERGED — PR #64 @ `d8f241c`)
- [x] `77b81f6b`: Instant scroll positioning on channel/DM switch (`behavior: "instant"` in `useLayoutEffect`), persisted per-channel scroll position + `data-message-id` anchor + `ResizeObserver` on `#messages`; reordered sidebar sections to Text → Voice → DMs.
- [x] `1a2a3ce9`: Wired `data-message-seq`, throttled scroll/focus/switch `syncVisibleReadReceipts()`, and `✓`/`✓✓` receipts on grouped continuation own messages.
- [x] `0f93aa02`: Wired `activeUploadProgress` bar above composer + per-attachment download/decrypt progress bar in chat feed (Graphite style).
- [x] `daaa4128`: Cross-channel E2EE File Manager across all accessible channels & DMs (`has_file` expand-only migration + ACL-checked `GET /api/messages/files` + channel/DM `<select>` filter + cross-channel jump-to-message).
- [x] `66ad69e1`: Server-hydrated `myPresenceStatus` via `presence.snapshot` (`self_status`), 5-min AFK auto-idle without clobbering `dnd`, multi-tab `idle` server resync, CSS `.idle` amber color fix, channel mute alignment (`hc_channel_notify_v1`), and strict DND suppression (chat, P2P call ringtone/notifications, Soundpad FX, offline FCM call pushes).
- [x] `7f8da307`: Presence status dots (`online`/`idle`/`dnd`/`offline`) on `TemplateAvatar` across DM menu, roster, chat messages, and DM card.

## PR 5 — `feat/v2.2-graphite-modals-autosave-and-true-modules` (READY FOR PR)
- [x] `7b7f32fc`: Unified embedded panels & modals (`SecurityV2Panel`, `AdminMcpKeysTab`, `AdminBotsTab`, `SoundpadModal`, `TotpResetSetupModal`, `MediaAttachments`/`FileTransferBar`, `cipher-modal`, `TemplateDialogs`) to Graphite tokens; converted `TemplateSettingsDialog` to instant auto-save (removed Save/Cancel footer, added live autosave badge); added smooth modal height/panel transitions disabled during drag-resize & reduced-motion; hid redundant desktop footer Close buttons via `.modal-close-mobile` (preserving mobile close); moved Plugins add button (`#plugin-new`) to compact `+` icon button in header with inline form at top.
- [x] `3b83fff1`: Added `builtin.soundpad` hybrid module + dynamic server module HTTP route registrar (`modules.RouteProvider` / `MountRoutes`) & WS handler registrar (`ws.Hub.RegisterModuleWSHandler` + `ws/module_bindings.go`) moving Whiteboard, Kanban, Soundpad, and MCP/Bots routes/WS out of hardcoded `handlers.go`/`hub.go` (plus MCP `soundpad_list`/`soundpad_delete` gating & `allow_custom_uploads` setting); separated admin global server toggle (`Сервер: Вкл/Выкл`) from per-client local disable (`У меня: Вкл/Выкл`, `hc_client_disabled_modules_v1`) and per-client rail pinning; fixed `canPinModuleToRail` so non-rail modules (`builtin.mcp`) never render a broken pin icon.

## Release — `v2.2.0` (PENDING)
- [ ] Merge Release Please PR `chore(main): release 2.2.0`, verify all Release jobs & artifacts, verify live `https://hc.nexxrt.com/healthz` (`version: "2.2.0"`), and mark all 14 Kanban tasks `done`.
