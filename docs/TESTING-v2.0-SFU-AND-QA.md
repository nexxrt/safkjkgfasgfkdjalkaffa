# HyperCord v2.0.0 — QA, SFU Load & Visual Parity Report

This document records the measured results of automated unit, integration, security, multi-client Pion Go-SFU load/chaos, real headless Edge WebRTC E2E, and template visual-parity testing executed on branch `feat/v2-modular-voice-ui` prior to release `v2.0.0`.

---

## 1. Test Suite Summary

| Component | Command | Result |
| :--- | :--- | :--- |
| **Go Backend (15 packages, `-race`)** | `cd server && go vet ./... && go test -race -count=1 ./...` | **15/15 packages PASS** (0 races, 0 failures) |
| **Go Static Binaries (`CGO_ENABLED=0`)** | `go build ./cmd/server ./cmd/mcp ./cmd/kanban-bot` | **3/3 PASS** |
| **Web Typecheck & Audit** | `cd web && npm audit --audit-level=high && npm run typecheck` | **0 vulnerabilities, 0 TS errors** |
| **Web Unit & Component Tests** | `cd web && npm test` (Vitest + Node security tests) | **42/42 Vitest files (178/178 tests) PASS** + **15/15 `e2ee-worker.node.mjs` PASS** |
| **Web Static Production Build** | `cd web && npm run build` (`next build --webpack`) | **PASS** (static export to `web/out`, `@scope` & Geist WOFF2 preserved) |
| **Windows Desktop (.NET 10)** | `dotnet restore --locked-mode && dotnet test -c Release --no-restore` | **37/37 tests PASS** |
| **Headless Edge 2-Browser E2E + Visual Parity** | Real `hypercord` server + 2 isolated Chromium/Edge CDP contexts | **ALL PASS** (0 page errors, 0 console errors) |
| **Python CI Metadata & Version Consistency** | `python scripts/version.py check` + `scripts/tests` | **Version consistent (`1.6.1`); 71/72 on Windows NTFS** (1 POSIX `chmod +x` mode test runs on Ubuntu CI) |

---

## 2. Multi-Client Pion Go-SFU Load & Chaos Measurements

Executed with `go test -race -v ./internal/sfu -run TestSFU` (`server/internal/sfu/sfu_load_e2e_test.go`) using real Pion WebRTC peer connections exchanging opaque E2EE-formatted Opus/VP8 RTP frames through the embedded Go-SFU:

### 2.1. Scaling Matrix (2 / 4 / 6 / 10 Simultaneous Peers)

| Peers | ICE Connect Time | Opaque E2EE RTP Pkts Forwarded | Aggregate Throughput | Forwarding Latency p95 (Max) | Go Heap Alloc | Race Detector |
| :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **2** | 147 ms | 48 | 41.6 kbps | 0.00 ms | 2.6 MB | Clean (`-race`) |
| **4** | 256 ms | 288 | 249.8 kbps | 0.66 ms | 3.9 MB | Clean (`-race`) |
| **6** | 376 ms | 720 | 624.5 kbps | 0.71 ms | 6.8 MB | Clean (`-race`) |
| **10** | 608 ms | 2,099 | 1,815.7 kbps | 0.55 ms (4.68 ms max) | 13.1 MB | Clean (`-race`) |

### 2.2. Functional, Isolation & Fault-Injection Scenarios

- **Multi-Room Isolation (3 concurrent rooms):** Zero cross-room RTP packet leakage across independent rooms; strict room peer cap enforced before WebRTC allocation.
- **Opaque Media E2EE v4 Forwarding:** Server forwards encrypted payloads verbatim without decryption or plaintext inspection; `web/security-tests/e2ee-worker.node.mjs` verifies bounded `graceMs` overlap on member join and immediate old-key revocation on member leave (15/15 PASS).
- **Mid-Call Screen Share Renegotiation & RTCP PLI:** Client-initiated `HandleOffer` mid-call adds VP8 video track cleanly without glare; subscriber RTCP PLI is forwarded to the publisher cleanly.
- **Mid-Call Join/Leave & Full SFU Restart Recovery:** Peers re-establish ICE and resume RTP forwarding after full SFU manager close/restart in **612 ms**.
- **Impaired Network (5% packet loss + 10–30 ms jitter) + Concurrent Direct P2P:** Simultaneous direct P2P audio + `RTCDataChannel("files")` and multi-user SFU room stay connected and deliver frames without deadlock or starvation.

---

## 3. Real Headless Edge Multi-Client E2E & Visual Parity Audit

Executed against the freshly compiled Go server serving `web/out` with two isolated headless Microsoft Edge (`Edg/158.0.4370.61`) browser contexts (`alice` admin + `bob` member) with fake audio/video devices:

### 3.1. End-to-End Flows Verified
1. **Onboarding & Real TOTP:** Admin setup (`POST /api/setup` + RFC 6238 TOTP) + invite creation (`POST /api/invites`) + member registration in separate browser context.
2. **Bidirectional E2EE Messaging:** `alice` ↔ `bob` encrypted messages decrypted live with **zero** false `"Не доставлено"` banners (Kanban `198899c6`).
3. **Modular Architecture UI & Gating:**
   - Verified all 4 built-in modules (`builtin.whiteboard`, `builtin.kanban`, `builtin.mcp`, `builtin.tamagotchi`) active in `#plugins-dialog` with **0 delete buttons**.
   - Disabled `builtin.kanban` → `GET /api/kanban` returned **`503`**; re-enabled → **`200`**.
   - Installed third-party `hybrid` module `e2e.demo.hybrid`, invoked `POST /api/modules/e2e.demo.hybrid/actions/ping`, observed live WebSocket sync in Plugins dialog, and uninstalled cleanly.
4. **Live 2-Browser Go-SFU Voice Channel (`Гостиная`):**
   - Both browsers joined `Гостиная` with 1 click; both reached `iceConnectionState: "connected"` and exchanged real audio RTP packets (`alice: out=28 / in=7`, `bob: out=11 / in=24` within first capture window).
5. **Single Active Voice Session Rule (Voice ↔ Direct P2P):**
   - While `alice` remained in `Гостиная`, `bob` left `Гостиная`, opened a private DM with `alice` (`POST /api/channels/dm`), and initiated a direct P2P call.
   - Verified `alice` received the floating incoming P2P call notification **without leaving `Гостиная`**.
   - Upon accepting, `alice` cleanly left `Гостиная` (`GET /api/voice/rooms` confirmed `0` participants in `voice-general`), displayed the room-exit notice, and established direct P2P WebRTC (`iceConnectionState: "connected"`).
   - Hanging up direct P2P left `alice` idle with **no automatic rejoin** to `Гостиная`.

### 3.2. Visual Parity vs `hypercord-template.html` (`1440×900`, `1024×768`, `390×844`)

| Element | Reference Template (`hypercord-template.html`) | Live HyperCord v2.0 | Match |
| :--- | :--- | :--- | :---: |
| `.shell` | `1440×900`, `rgb(5, 5, 5)`, `radius 10px`, border `rgb(55, 55, 55)` | `1440×900`, `rgb(5, 5, 5)`, `radius 10px`, border `rgb(55, 55, 55)` | Exact |
| `.rail` | `52×898`, `rgb(5, 5, 5)` | `52×898`, `rgb(5, 5, 5)` | Exact |
| `.sidebar` | `238×898`, `rgb(23, 23, 23)`, `radius 18px 0 0 18px` | `238×898`, `rgb(23, 23, 23)`, `radius 18px 0 0 18px` | Exact |
| `.stage` | `918×898`, `rgb(23, 23, 23)` | `918×898`, `rgb(23, 23, 23)` | Exact |
| `.composer` | `866×52`, `rgb(37, 37, 37)`, `radius 32px`, border `rgb(48, 48, 48)` | `866×52`, `rgb(37, 37, 37)`, `radius 32px`, border `rgb(48, 48, 48)` | Exact |
| `#team-pane` | `230×898`, `rgb(23, 23, 23)` | `230×898`, `rgb(23, 23, 23)` | Exact |
| Studio `<dialog>` modals & PiP | Centered translucent `graphite` modals; unclipped floating PiP | Centered via `dialog.studio-window:modal { margin: auto }`; floating overlays portaled to `document.body` | Exact |

*(Visual inspection caught and resolved 3 live defects before merge: Tailwind Preflight overriding `dialog:modal` centering, `.stage` `isolation: isolate` clipping fixed PiP/incoming-call cards behind `#team-pane`, and `POST /api/channels/dm` `user_id` field mismatch.)*

---

## 4. Resolved Live Kanban Bugs (5/5 Verified)

| Kanban ID | Defect | Root Cause | Fix & Verification |
| :--- | :--- | :--- | :--- |
| `7552281d` | SSH auth.log counter unavailable in Docker | Container lacked read-only host `/var/log` mount & `adm` GID, and `ssh_metrics.go` only probed container-local paths | Added `:ro` `/host-log` mount + `group_add: ["${HOST_ADM_GID:-4}"]` in `deploy/docker-compose.yml`, plus regular-file readability probe & `/data/ssh-failed-count.json` fallback in `ssh_metrics.go` (`modules_voice_media_test.go`). |
| `198899c6` | Delivered messages intermittently marked as failed | Outbox ACK timeout raced `msg.new` / `msg.sync.res` / HTTP load when `seq` arrived out-of-band | Added `deliveredIdsRef`, early-delivery reconciliation on `msg.sync.res` & HTTP history load, and 15s ACK timeout (`v2-regressions.test.ts` + live Edge E2E). |
| `24826b50` | Soundpad effects did not play | `ws/hub.go` `fx.trigger` switch omitted `"soundpad"` case, and client audio playback lacked gesture-unlocked `AudioContext.resume()` | Added `"soundpad"` case with `sound_id` validation in `hub.go` + shared unlocked `AudioContext` + `decodeAudioData` in `soundpad-effects.ts` (`modules_voice_media_test.go` + `v2-regressions.test.ts`). |
| `01ac3235` | Shared Media Player lacked comprehensive tests | Missing backend upload/Range/sync/close integration coverage | Added end-to-end upload, HTTP `206 Partial Content` Range streaming, WS `media.sync` broadcast, and close cleanup tests in `modules_voice_media_test.go`. |
| `0d28d0fc` | Dragging chat images triggered re-upload | Shell `onDragOver`/`onDrop` accepted internal DOM drags of in-app `<img>` tags | Added `draggable={false}` on chat/avatar images + `isExternalFileDrag` guard rejecting internal drags (`drag-drop-guard.ts`, `v2-regressions.test.ts`). |
