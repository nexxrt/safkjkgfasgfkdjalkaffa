# PLAN: HyperCord v2.1 Audit Remediation & v14 Final Design Parity

**Base:** `origin/main` @ `08fd319e8aa7746143a6f7e08bbd58ea5c8274cc` (`v2.0.0`)
**Audit Source:** `hypercord-v14-audit-v2.md` (50 unique HC findings + `ARCH-01…11`)
**Design Source:** `design.md` + `hypercord-v14-resizable-layout.html`

## Approved Owner Decisions
1. **Execution order:** 4 focused sequential PRs (`PR 1` Security/ACL/MCP → `PR 2` Voice Audio/E2EE/Chat UX → `PR 3` Final v14 Resizable UI & Graphite Dialogs → `PR 4` Real Module Adapters & Lifecycle), merging each after green `CI / quality-gate` & `Security / security-gate`, then releasing via Release Please.
2. **Design spec conflict resolution:** Priority to `design.md` (`люди → закрепы → поиск` header order; editable `status` + Security/Logout inside Graphite Profile), keeping `145 px` header gradient from HTML v14.
3. **Feature consolidation (§9 `design.md`):** Remove Tamagotchi and Shared Media Player from Functions / Spotlight / Plugin Catalog (preserving DB data); unify Server Monitor, Calls/E2EE, Security/Devices, and Admin MCP/Bots into role-gated Graphite Settings tabs; keep Soundpad exclusively inside active call controls; restore v14 Functions entries (`Команды`, `Быстрый переход`, `Пригласить участника`, `Горячие клавиши`).

---

## PR 1 — `fix/v2-security-acl-hardening` (MERGED — PR #55 @ `c34e45c`) (`ARCH-06`, `ARCH-07`, `ARCH-11` + `HC-23…31, 33…36, 39…50`)
- [x] `HC-23`: Enforce caller ACL on module KV/actions/events; non-admin only accesses own `user:<selfID>` KV scope; enforce `kv_namespaces` allowlist; disallow arbitrary scopes.
- [x] `HC-24` (`ARCH-11`): Atomic SQLite transaction for module KV key cap (256) + aggregate 1 MiB byte quota (accounting for update delta); fail-closed on DB errors.
- [x] `HC-25`: Correct SemVer prerelease precedence & caret `^0.x` / `^0.0.x` upper bounds.
- [x] `HC-26`: Consistent `Optional` dependency compatibility on `Update` so runtime matches post-Bootstrap state.
- [x] `HC-27`: Persistence-first (write SQLite before mutating runtime state/subscriptions) in `UpdateSettings` & `SetEnabled`.
- [x] `HC-28`: Audience-scoped module events (`self` / `admins` / `channel` / `room` / `server_only`) with ACL enforcement + per-user/per-module rate limiting.
- [x] `HC-29`: DAG cycle detection on `Install`/`Update` + topological activation order in `Bootstrap`.
- [x] `HC-30`: Enforce `Entrypoints.Server.Actions` allowlist BEFORE dispatching native handlers; declare all actual builtin actions in manifests; remove echo fallback on unknown actions.
- [x] `HC-31`: Validate `SettingField.Default` in `ValidateManifest` and normalize settings on `Install`.
- [x] `HC-33`: Align Go & TS manifest schemas (`slot`, `ClientAction`, `kv_namespaces`, `secret`) and require kind-specific entrypoints (`client`/`server`/`hybrid`).
- [x] `HC-34`: Field-level settings migration on `Update` (preserve compatible settings; reset only incompatible fields to new default).
- [x] `HC-35`: Enforce HTTPS-only for `server:webhook` (reject `http://`, block HTTPS→HTTP redirect downgrade, forbid secrets in manifest URL).
- [x] `HC-36`: Remove Core routes `/api/status`, `/api/metrics` from `builtin.tamagotchi` manifest so every declared module route is gated.
- [x] `HC-39`: Permission/kind matrix enforced in `ValidateManifest` AND runtime `RequirePermission`.
- [x] `HC-40`: Owning `ModuleID` on MCP `ToolDef`; centralized enabled gate in `tools/list` & `tools/call`.
- [x] `HC-41`: On `builtin.mcp` disable, revoke MCP WS tickets, close active MCP WS connections, and enforce module gate in `authenticateWebSocketRequest` + `Hub.register`.
- [x] `HC-42`: On user role change, revoke WS tickets, disconnect active WS connections for that user, and check live role on privileged WS operations.
- [x] `HC-43`: Remove global unauthenticated 120-failure MCP lockout across all IPs (keep strict per-IP throttling).
- [x] `HC-44`: Split public vs admin `users_get` / `users_list` DTO (hide disabled accounts & foreign device/TOTP metadata from non-admins).
- [x] `HC-45`: Enforce high-entropy validation on `MCP_BOOTSTRAP_KEY` (reject low-entropy repeated characters) + audit logging + visibility flag in `mcp_keys_list`.
- [x] `HC-46`: Validate `expires_in_hours` (>= 1 and <= 87600) in both MCP & REST key creation.
- [x] `HC-47`: Reject room-key grant to MCP keys without `E2EEPubkey` or bots without `HasClientE2EEKey`; never generate/discard fake server X25519 keys; accurate `e2ee_ready`.
- [x] `HC-48`: Use channel-scoped `ListMessagesAfterChannelForUser` + `has_more` in MCP `chat_list_messages(after_seq)`.
- [x] `HC-49`: Bind `sender_device_id` ownership in MCP `sendMessageAs` (reject foreign device IDs) and resolve server-assigned `actor.DeviceID` in `cmd/mcp`.
- [x] `HC-50` (`ARCH-07`): Dedicated `module_secrets` table & `PublicState` redaction — exclude secret settings and `WebhookURL` from `GET /api/modules*` and `module.updated` WS broadcasts; admin-only `/admin` and `/secrets` endpoints.

## PR 2 — `fix/v2-voice-audio-e2ee-chat` (MERGED — PR #57 @ `5eef98c`) (`HC-01…04, 10, 12, 13`, `ARCH-09`)
- [x] `HC-01`: Fix 4 root causes of voice silence:
  - Dynamic HMAC-SHA1 coturn TURN UDP+TCP credentials provider (`SetICEServersProvider`) for embedded Go-SFU inside Docker bridge NAT (`server/internal/sfu/sfu.go`, `server/internal/ws/voice.go`, `server/internal/api/handlers.go`, `sfu_ice_test.go`).
  - Eliminate Media E2EE v4 dynamic voice key clobber in `useCallManager.ts` (`workerKeyInitializedRef` + `activeVoiceMediaKeyRef`), plus prevent `pc.ontrack` stream object churn on `onunmute`.
  - Upgrade `RemoteAudioElement` (remove `display: none`, track `"playing" | "blocked" | "paused"`, add synchronous user-gesture `#call-unlock-audio` button, force `StreamVideo` default `muted={true}`).
  - Add real WebRTC `outbound-rtp`/`inbound-rtp` `CallAudioDiagnostics` bar (`#call-audio-diagnostic`) & truthful `stageLabel` (`Вызов…`/`Подключение…`/`Переподключение…`/`Нет связи (ICE)`/`На связи`).
  - Verified with live 2-browser headless Edge FFT `AnalyserNode` E2E: bidirectional 440 Hz / 880 Hz audible tones (`445 Hz` / `879 Hz`, RMS `0.283`) in plain SFU, Mute/Unmute, Deafen/Undeafen, SFU + Media E2EE v4 post-grace (`6.5s+`), and Direct P2P.
- [x] `HC-02`: Check `supportsWebRTCEncodedTransform()` consistently across offer/start/join/accept; track `rejectedCallIdsRef`; clear stale `callError` on new compatible call; cancel unanswered incoming P2P call without tearing down active voice room.
- [x] `HC-03` (`ARCH-09`): Shared `formatMessagePreview(message, members)` and `resolveCallPeerDisplayName(peerId, members)` eliminating raw `📞CALL:::` strings and raw UUID leaks across feed, pins, search, quotes, composer banners, and delete confirm; restore rich `ChatMessageBody` interactive cards (polls, todos, Kanban cards) + preserve file captions.
- [x] `HC-04`: Graphite `#delete-confirm-dialog` (Cancel/Escape preserves message; Confirm deletes) and honest `copyToClipboard` feedback (`"Скопировано"` only on `true`; selectable `#copy-fallback-dialog` on failure).
- [x] `HC-10`: Pure per-channel `draftsByChannel` + `quietByChannel` state (`composer-channel-state.ts`), pre-edit draft restoration on Cancel/Escape/channel switch, coarse-pointer/IME/Shift+Enter send guards, and `#silent-send` blur on click.
- [x] `HC-12`: Real group voice room direct P2P file transfer (`ensureGroupP2PFileChannel` / `file.p2p.*` E2EE signal routed by `to_device_id` without disturbing Go-SFU PC), participant selector (`#transfer-recipient`), abort on peer leave, and verified 64 KiB binary E2E SHA-256 match.
- [x] `HC-13`: Decouple voice room chevron collapse/expand (`expandedVoiceIds`) from joined state; row click joins & expands once without duplicate join; chevron collapses/expands cleanly while joined.

## PR 3 — `feat/v2-ui-v14-resizable-parity` (MERGED — PR #58 @ `861d12f`) (`HC-05…09, 11, 14, 16…22`, `ARCH-10`)
- [x] `HC-05`: Exact v14 DM right-side card (`.dm-card-head` / `.dm-dot` / `.dm-call-actions` with equal `Позвонить` + `Видео`, `О пользователе`, `Общие файлы · N` + `Все файлы`, `Закреплённое`, mute toggle persisted per channel, zero duplicate header phone call button, clean ellipsis truncation for long usernames).
- [x] `HC-06`: Unified Graphite `TemplateFilesDialog` replacing legacy `FilesPanel` across rail, mobile sidebar, DM card (`Все файлы` & channel pre-filter), and Spotlight; resizable `.files-split` with live E2EE image/UTF-8 text preview, category/search/sort controls, `FileTransferBar`, jump-to-message, download, and upload.
- [x] `HC-07` & `HC-08`: Single unified Graphite `TemplateSettingsDialog` replacing legacy `SettingsModal` and standalone `ServerMonitorModal` (v14 top-3 categories `Интерфейс`/`Сообщения`/`Уведомления` + `Размеры панелей` `#layout-reset`, consolidated `Звонки и E2EE`, `Безопасность` + `SecurityV2Panel`/Logout, and strictly admin-gated `Монитор сервера` & `MCP и боты`); exact v14 resizable layout engine (`useResizableLayout.ts`, `hypercord.layout-sizes.v1`, 50 accessible `role="separator"` grips, independent `nav` vs `nav-mobile`, double-click & Settings reset).
- [x] `HC-09`: Unified context menus across messages (reactions, Reply, Thread, Kanban task, Copy, Pin, Edit, Delete), text channels, DM rows, and voice rooms via right-click, `.ctx-row-control`, `Shift+F10`/`ContextMenu`, and 520 ms touch long-press, with viewport clamping, keyboard navigation, and focus restoration; Graphite `#thread-dialog`.
- [x] `HC-11`: Independent `rosterCollapsed` vs `dmCardCollapsed` state with fixed `.roster-collapsed`/`.dm-panel-collapsed` shell classes, auto-collapse/restore DM card during DM calls, and full v14 `#pip-grip` keyboard drag/magnetic snap + `visualViewport` clamping.
- [x] `HC-14`: Restored exact 4 v14 Functions entries (`Команды`, `Быстрый переход`, `Пригласить участника` with real `POST /api/invites` Graphite `#invite-dialog`, `Горячие клавиши` `#shortcuts-dialog`); removed Tamagotchi, Shared Media Player, and Soundpad from Functions/Spotlight (keeping Soundpad exclusively in active call controls).
- [x] `HC-16`: Two-column v14 Graphite Plugins catalog (`Публичные`/`Личные` tabs, `Настройки каталога`, `ПОПУЛЯРНЫЕ`/`НОВОЕ`/`ЗАКРЕПЛЁННЫЕ`/`УСТАНОВЛЕННЫЕ`, inline `#new-plugin-form`, Tamagotchi hidden per A3); Whiteboard & Kanban outer shells aligned to Graphite v14 tokens.
- [x] `HC-17`, `HC-18`, `HC-19`, `HC-20`: Dynamic `aria-expanded`/`aria-controls` on `#members-toggle` & focus restoration in `StudioDialog`; short-message `.send-flight-text` animation respecting `prefers-reduced-motion`; compact GIF modal (`#gif-grid` bounded scroll, uniform `16:10` tiles, always-visible local GIF button); Graphite v14 Auth/Onboarding screen (`OnboardingView.tsx`) with honest Passkey availability state.
- [x] `HC-21` & `HC-22` (`ARCH-10`): Verified paired live vs pinned `hypercord-v14-resizable-layout.html` (`SHA-256: 1751270498aa7b3e2ff2b8b4be70c3c0b69d30033f1d747c9d13bb88cd645863`) at `1807×909` (0 px diff on rail/sidebar/stage/teamPane/composer; exact DM card `x:1512, y:54, w:286`) plus 8-viewport matrix (`320, 390, 760, 761, 1119, 1120, 1440, 1807`) with zero horizontal overflow and valid composer/send hitboxes (`12/12` audit checks PASS; `44/44` Vitest files / `189/189` tests + `15/15` E2EE worker tests PASS). Note: native Android/Windows/Linux WebView wrappers remain covered by their CI build/unit suites rather than live device UI E2E.

## PR 4 — `feat/v2-module-adapters-runtime` (`HC-15, 32, 37, 38`, `ARCH-01…05, 08`)
- [x] `HC-15`, `ARCH-01`, `ARCH-02`: Created real built-in `ClientModuleAdapter` factories (`web/src/modules/builtin-adapters.ts`: Whiteboard, Kanban, MCP) with `onActivate`, `onDeactivate`, `onSettingsChange`, and structured UI `getContributions` (rail, Spotlight, message context actions, open handler), wired from composition root (`web/src/app/page.tsx`) into `useModules({ adapters })`. Decoupled `TemplateWorkspace.tsx` from all hardcoded `BUILTIN_MODULE_IDS` branches and feature modal imports (enforced by static import-boundary regression test in `pr4-module-runtime.test.tsx`).
- [x] `ARCH-03`: Extracted shared `server/internal/kanban/service.go` owning all Kanban validation, metadata merging, audit logging, WebSocket broadcasts, and module-enabled enforcement; delegated BOTH REST (`kanban_whiteboard_handlers.go` + `builtin.kanban` `tasks.list` action) and MCP (`tools_kanban.go`) through the single `kanban.Service` owner (`service_test.go` + `TestPR4_KanbanSharedOwnerAcrossRESTAndMCP`).
- [x] `ARCH-04` & `ARCH-05`: Upgraded `CustomModuleDialog` to render declarative `entrypoints.client.actions` (including `input_label` inputs dispatching typed payloads to `server_action` or server-ack-first `event_topic`, plus explicit warnings on unsupported `view_type`); added inline third-party package upgrade (`PUT /api/modules/{id}`) and module settings editing in `PluginsDialog`.
- [x] `HC-32`: Replaced delimiter-ambiguous module storage keys with unambiguous length-prefixed `hc_mod_v2:<len>:<moduleId>:<key>` encoding (explicitly documented as same-origin namespace hygiene, not an OS/iframe security sandbox) with collision/clear regression tests.
- [x] `HC-37`: Implemented tri-state fail-closed module registry (`idle` / `loading` / `ready` / `error`, `getModuleAvailability`, fail-closed `isModuleEnabled` returning `true` only when `registryState === "ready"` and active) plus visible error + retry banner (`#plugins-registry-error`) in `PluginsDialog`.
- [x] `HC-38`: Implemented explicit `ModuleRuntimeController` adapter lifecycle state machine (`idle` / `activating` / `active` / `failed` / `deactivating`) with serialized per-adapter transition queues, subscription rollback & visible `moduleErrors` on `onActivate` rejection, disable-while-activating cancellation cleanup, and logout/unmount teardown.
- [x] `ARCH-08`: Server-ack-first `ScopedCoreAPI.emit` with correlation `event_id` and bounded `BoundedEventDeduper` preventing duplicate delivery on WS echoes and guaranteeing 0 local deliveries on POST rejection; implemented backend `Event.EventID`, `Event.Audience`, `EmitModuleEventWithOptions`, and ACL-filtered `GET /api/modules/events` + `GET /api/modules/{id}/events` (`TestPR4_ModuleEventIDAndACLFilteredHistory`).
