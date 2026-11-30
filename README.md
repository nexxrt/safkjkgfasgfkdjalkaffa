![HyperCord](hypercord_banner.png)

HyperCord is a private messenger for a crew of 2–10. It's self-hosted, invite-only, and end-to-end encrypted. Text, voice and video calls, screen sharing, file sharing, reactions, a shared whiteboard, and a media player — all in one place.

Your conversations stay with your crew. No public sign-up; access stays invite-only. Keep it locked.

## Table of Contents

- [Project Layout](#project-layout)
- [Features](#features)
  - [Security and Authentication](#security-and-authentication)
  - [Chat and Channels](#chat-and-channels)
  - [Calls and Notifications](#calls-and-notifications)
  - [MCP and Bots](#mcp-and-bots)
- [Getting Started](#getting-started)
- [Production Deployment](#production-deployment)
- [Testing](#testing)
- [Documentation](#documentation)

---

## Project Layout

Here's the quick map of the repo. Each part has a clear job.

| Path | What's in there |
|:---|:---|
| `server/` | Go backend handling the HTTP API, WebSocket hub, E2EE relay, FCM notifications, and RFC 6238 TOTP. Runs `coder/websocket` and `modernc.org/sqlite` without CGO. |
| `web/` | Next.js web client with static export (`web/out`). The backend serves it directly, and WebView clients use the same build. |
| `android/` | Kotlin Android client (`HyperCordAndroid`) with Firebase Cloud Messaging (FCM) and background push notifications. |
| `windows/` | Windows desktop client built with .NET 10, WinForms, and WebView2. Comes with system tray integration, native notifications, and background startup. |
| `deploy/` | Production Docker Compose setup, Caddyfile, and coturn configuration for Ubuntu VPS deployments. |
| `SPEC.md` | Technical specs and cryptographic invariants. |
| `docs/CI_CD.md` | CI/CD setup, security checks, and release procedures. |
| `SECURITY.md` | How to report security vulnerabilities. |

## Features

### Security and Authentication

Invite-only access, TOTP-backed login, and end-to-end encryption keep the circle tight.

- End-to-end encrypted messaging.
- Username login with six-digit TOTP verification (RFC 6238).
- Invite-only registration. No public signup.
- Admin-controlled TOTP reset with a one-time six-digit recovery code.
- QR-code enrollment when setting up a new TOTP authenticator.
- Active device sessions: review devices signed into your account and revoke a device, its sessions, push registration, and WebSocket access.
- Automatic room-key rotation whenever somebody new joins.

When someone new joins, the room key rotates automatically so everyone stays in sync.

### Chat and Channels

Set up channels around how your crew works.

- Text channels with configurable names and participant access lists (`allowed_users`).
- Read receipts (`✓` / `✓✓`) so you can see when somebody got your message.
- Silent messages using `/silent` when you don't want to ping the crew.
- Built-in audio and video player.
- Image viewer for checking out shared pictures.
- Context menus with Discord- and Telegram-style interactions.

Share files, media, and reactions without jumping between apps.

### Calls and Notifications

Desktop and mobile users can both catch incoming calls.

- WebRTC voice and video calls.
- Screen sharing.
- Desktop-client prioritization for incoming calls.
- Incoming-call buffering for offline users. If someone is offline when a call comes in, the notification is delivered when they next open the app.
- FCM push notifications on Android.
- System tray notifications on Windows.
- Custom notification sounds and ringtones.
- Presence states: `Online`, `Away`, and `Do Not Disturb`.
- Device type indicators (desktop/mobile).

### MCP and Bots

Got agents handling the busywork? Connect them through MCP and keep permissions scoped.

- Streamable HTTP MCP endpoint (`POST /mcp`).
- Local `stdio` bridge (`server/cmd/mcp`).
- Scoped API-key authentication (`hcmcp_...`).
- Kanban board management.
- User and channel management.
- E2EE chat access, with optional local client-side encryption in `cmd/mcp`.
- Chatbot integration with a separate `MAX_BOTS` quota.
- Whiteboard management.
- File operations.
- Soundpad functionality.

Agents can use only the tools their scoped API keys permit.

---

## Getting Started

Bruh, let's get HyperCord running locally.

### Requirements

Before you start, make sure you have:

- Go
- Node.js and npm
- .NET 10 SDK
- Android SDK (if you're building the Android app)

### Backend and Web Client

First, grab the environment config. Copy `.env.example` to `.env` in the repository root:

```powershell
Copy-Item .env.example .env
```

Set `SETUP_TOKEN` in `.env` if you need to change it.

Build the web client:

```powershell
cd web
npm ci
npm run build
```

Start the backend:

```powershell
cd ..\server
go run ./cmd/server
```

The server will be up at `http://localhost:8080`. It'll serve the web client from `web/out` and create the SQLite database under `./data`.

### Windows Desktop

To build the Windows client, restore dependencies and publish it:

```powershell
dotnet restore windows/HyperCord.csproj -r win-x64 --locked-mode

dotnet publish windows/HyperCord.csproj -c Release -r win-x64 --self-contained true -p:PublishSingleFile=true
```

That'll produce a self-contained Windows build.

### Android

To build the Android debug APK, run:

```powershell
cd android
.\gradlew.bat :app:assembleDebug --no-daemon
```

---

## Production Deployment

The production stack runs through `deploy/docker-compose.yml`.
The host needs Docker Engine, the Docker Compose v2 plugin, and `flock` from `util-linux`.

The stack has three main services:

| Component | What it does |
|:---|:---|
| HyperCord Server | Runs the backend and application API. |
| Caddy | Handles the reverse proxy and HTTPS. |
| coturn | Handles TURN/STUN traffic for WebRTC connections. |

For the full rundown, check [`deploy/README.md`](deploy/README.md). It's got the environment variables, persistent volumes, backup setup, and GitHub Container Registry (GHCR) configuration.

### Network Ports

Allow these ports through your firewall:

| Port | Protocol |
|:---|:---|
| `80` | TCP |
| `443` | TCP |
| `3478` | TCP / UDP |
| `5349` | TCP |
| `49160–49200` | UDP |

These rules allow WebRTC traffic to reach the TURN service.

---

## Testing

No cap: run the checks for each part of the stack before merging or releasing.

### Go

```bash
set -euo pipefail
cd server
unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
  echo "$unformatted"
  exit 1
fi
go vet ./...
go test -race ./...
```

### Web

```bash
set -euo pipefail
cd web
npm ci
npm run typecheck
npm test
npm run build
```

### Android

```bash
cd android
./gradlew \
  --dependency-verification=strict \
  :app:lintDebug \
  :app:testDebugUnitTest \
  :app:assembleDebug \
  --no-daemon
```

### Windows

```powershell
dotnet test windows/HyperCord.Tests/HyperCord.Tests.csproj `
  --configuration Release
```

---

## Documentation

Need the full technical picture? Start here:

| Document | What's covered |
|:---|:---|
| [`SPEC.md`](SPEC.md) | Technical specification and cryptographic invariants. |
| [`SECURITY.md`](SECURITY.md) | Security vulnerability reporting. |
| [`docs/CI_CD.md`](docs/CI_CD.md) | CI/CD, security checks, and release procedures. |
| [`deploy/README.md`](deploy/README.md) | Production deployment instructions. |
| [`CHANGELOG.md`](CHANGELOG.md) | Release history and changes. |
