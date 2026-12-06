# HyperCord — Техническая спецификация (`SPEC.md`)

## 1. Цель и рамки

Приватный саморазвёртываемый E2EE-мессенджер для доверенной группы (2–10+ участников): чат, голосовые и видеозвонки (P2P Mesh + встроенный Go-SFU), демонстрация экрана, файлы, канбан-доска, совместная доска, общий медиаплеер и Zero-Knowledge MCP-интеграции.

Приоритеты по убыванию: **приватность (Zero-Knowledge E2EE)**, **удобство для пользователя**, **минимальная нагрузка на VPS**, **надёжность и проверяемость**.

**Поддерживаемые платформы:**
- **Web / PWA (`web/`):** основной клиент на Next.js (статический export `web/out`, раздаётся напрямую Go-сервером), включая static-only Service Worker (`sw.js`, строго `network-only` для `/api/*`, `/mcp`, `/ws`).
- **Windows (`windows/`):** нативный десктоп-клиент на .NET 10 + WinForms + WebView2 (профили серверов Prod/Staging/Custom, DPAPI vault для локального KEK, сохранение геометрии окна, бейдж непрочитанных в трее, глобальные хоткеи `Ctrl+Shift+M` / `Ctrl+Shift+V`, проверка обновлений по `SHA256SUMS`, опциональная Authenticode-подпись).
- **Linux (`linux/`):** нативный десктоп-клиент на **Rust + Tauri v2 + WebKitGTK** со строгой политикой origin (`url_policy.rs`), системным треем, нативными уведомлениями, глобальными хоткеями и переключением сервера.
- **Android (`android/`):** Kotlin WebView-оболочка с Firebase Cloud Messaging (`installation_id`), Foreground Service + Full-Screen Intent для входящих звонков (`CallNotificationService`), аппаратным Android Keystore AES-256-GCM vault (`AndroidKeystoreVault`), Android Share Sheet (`ACTION_SEND`) и настраиваемым HTTPS-сервером.
- **MCP CLI & Bots (`server/cmd/mcp`, `server/cmd/kanban-bot`):** Zero-Knowledge локальный `stdio`-мост (`hcmcp2_` composite token) и event-driven WebSocket-боты.

**Модель «2 → 10 пользователей»:**
- Приватная комната без публичной регистрации (`invite-only`), роли `admin` и `member`, лимиты `MAX_USERS` и `MAX_BOTS` в `.env`.
- Мультиустройственность с управлением и отзывом активных сессий и устройств (`/api/devices`).

---

## 2. Архитектура

```text
 ┌──────────────────────────┐    WSS (сигналинг, чат, SFU, события)    ┌────────────────────────┐
 │ Клиенты: Web / PWA /     │ ◄──────────────────────────────────────► │  Go-сервер (Go 1.26)   │
 │ Windows (.NET 10) /      │    HTTPS (файлы, бандлы, MCP, REST API)  │  + SQLite (modernc)    │
 │ Linux (Rust/Tauri v2) /  │                                          │  + Embedded Go-SFU     │
 │ Android (Kotlin)         │                                          │    (pion/webrtc v4)    │
 └────────────┬─────────────┘                                          └───────────┬────────────┘
              │  2–4 участника: WebRTC P2P Mesh (DTLS-SRTP + Media E2EE v4)        │
              │  5–10 участников: Embedded Go-SFU (opaque E2EE RTP forwarding)     │
              │  Fallback через coturn при симметричном NAT                 ┌──────┴──────┐
              ▼                                                             │   coturn    │
 ┌──────────────────────────┐                                               └─────────────┘
 │   Участники B .. N       │                                               ┌─────────────┐
 └──────────────────────────┘                                               │    Caddy    │ TLS 1.3 + PQC
                                                                            └─────────────┘
```

Компоненты на Ubuntu VPS (`deploy/docker-compose.yml`):
- **Caddy:** автоматический TLS 1.2/1.3 с гибридным постквантовым обменом ключей (`X25519MLKEM768`), строгим CSP, HSTS, `Permissions-Policy` и reverse proxy на Go-сервер.
- **Go-сервер:** HTTP API (разбит на доменные модули в `internal/api/`), WebSocket hub, встроенный Go-SFU (`internal/sfu/`), Zero-Knowledge MCP (`internal/mcp/`), аудит-логи, Prometheus `/api/admin/metrics/prometheus`, read-only парсер SSH-попыток.
- **SQLite:** `modernc.org/sqlite` (без CGO), WAL-режим, идемпотентные обратно-совместимые миграции.
- **coturn:** STUN/TURN с временными HMAC-кредитами (`use-auth-secret`).

---

## 3. Технологический стек

| Слой | Технология |
| :--- | :--- |
| Web / PWA | Next.js 16 (Static Export), React 19, TypeScript, `@noble/ciphers`, `@noble/hashes`, `@noble/curves`, `@noble/post-quantum` (ML-KEM-1024) |
| Windows Desktop | .NET 10 LTS, WinForms, WebView2, Win32 DPAPI (`crypt32.dll`), Global Hotkeys (`user32.dll`) |
| Linux Desktop | Rust (2021), Tauri v2, WebKitGTK 4.1, system tray, `url_policy` + XDG config |
| Android | Kotlin, Android WebView, Firebase Messaging + Firebase Installations, `AndroidKeyStore`, `CallNotificationService` |
| Backend | Go `1.26.11` (stdlib `crypto/mlkem`, `crypto/fips140`), `coder/websocket`, `modernc.org/sqlite`, `pion/webrtc/v4` |
| Деплой (VPS) | Docker Compose + Caddy + coturn (Ubuntu Linux, UID 10001, read-only rootfs, `cap_drop: ALL`) |

---

## 4. Криптография, E2EE, PQC и соответствие стандартам

### 4.1. Регистрация, вход, MFA и Passkeys
1. **Первый запуск (Админ):** `POST /api/setup` с `SETUP_TOKEN`, логином, паролем и обязательной привязкой TOTP (RFC 6238).
2. **Приглашения:** одноразовые инвайт-коды (`POST /api/invites`, TTL 24 часа).
3. **Аутентификация:** Ed25519 challenge-response + TOTP (6 цифр), **одноразовые TOTP recovery codes** (SHA-256 хеши в `totp_recovery_codes`) и **WebAuthn / Passkeys** (ES256 / Ed25519, `webauthn_credentials`, с проверкой challenge, origin, RP ID и `signCount`).
4. **Аудит:** неизменяемый журнал `audit_logs` фиксирует все операции входа, неудачные попытки, выпуск/отзыв ключей, Passkeys, recovery codes и административные действия.

### 4.2. Bundle v2 (Zero-Knowledge для сервера)
- **KDF:** Argon2id v1.3 (`memory = 64 MiB`, `iterations = 3`, `parallelism = 1`, `salt = 16 bytes`, `KEK = 32 bytes`). Пароль никогда не передаётся на сервер.
- **Ключи пользователя:** `auth_keypair` (Ed25519), `identity_keypair` (X25519), опциональная постквантовая пара **ML-KEM-1024** (`users.pqc_kem_pubkey`, FIPS 203).
- **Локальная защита KEK:** Windows — Win32 DPAPI (`DpapiVault.cs`); Android — аппаратный `AndroidKeyStore` AES-256-GCM (`AndroidKeystoreVault.kt`); Web — только в RAM вкладки (zero plaintext KEK в `localStorage`).

### 4.3. Ключи комнаты, гибридный PQC (`hc-seal-v2`) и CNSA 2.0 профиль v3
- **Классическое заворачивание (`v1`):** X25519 ephemeral ECDH + XChaCha20-Poly1305.
- **Гибридный постквантовый обмен (`hc-seal-v2`):** `X25519 + ML-KEM-1024` (NIST FIPS 203, Go stdlib `crypto/mlkem` & Web `@noble/post-quantum`) → `HKDF-SHA-384` → `AES-256-GCM` для передачи `room_key` новым участникам с защитой от атак «Harvest Now, Decrypt Later».
- **Шифрование сообщений:**
  - `v1/v2` (совместимость): `XChaCha20-Poly1305` с subkey `HKDF-SHA-256(room_key, "hc_msg01:1")` и AAD `message_id|sender_device_id|epoch`.
  - `v3` (CNSA 2.0-ориентированный профиль): `AES-256-GCM` с subkey `HKDF-SHA-384(room_key, "hc_msg_cnsa_v3")` и 96-битным случайным nonce (`DecryptMessageAny` прозрачно читает v1/v2/v3).
- **FIPS 140-3 режим сервера:** сервер поддерживает запуск с `GODEBUG=fips140=on` и отражает статус `fips140_enabled` в `/api/status` и `/api/metrics`.
- **Safety Numbers:** 6×5 цифр + эмодзи-отпечаток активного `room_key` для визуальной проверки отсутствия MITM.
- **Media E2EE v4:** WebRTC `RTCRtpScriptTransform` (`/e2ee-worker.js`) с автоматической перегенерацией ключа при смене `key_epoch` во время звонка.

---

## 5. Функциональные возможности

- **Чат:** Markdown, code blocks, replies, **E2EE Threads** (`thread_root_id` + боковая панель треда), **E2EE Polls** (`/poll Вопрос | Вариант 1 | Вариант 2` + `/api/messages/{id}/poll-votes`), `@username`/`@all` упоминания с подсветкой и per-channel режимом уведомлений (`all` / `mentions` / `muted`), per-channel черновики, **viewport-only read receipts** (сообщения ниже области видимости не помечаются прочитанными при скролле вверх), реакции, закрепление, `/silent`, `/todo`.
- **Зашифрованный клиентский поиск по всей истории:** локальный индекс в `IndexedDB` (`hypercord_e2ee_search_v1`), каждая запись зашифрована `XChaCha20-Poly1305` ключом `HKDF-SHA-256(KEK, "hc_local_idx_v1")`; фильтры по тексту, каналу, автору, диапазону дат и типу вложений; очищается при выходе.
- **Звонки и SFU:** WebRTC P2P Mesh (2–4 участника) и встроенный Go-SFU (`pion/webrtc/v4`, 5–10 участников с пересылкой непрозрачных E2EE RTP-пакетов), **AudioWorklet RNNoise/DSP** шумоподавление (`/rnnoise-worklet.js`), **Push-to-Talk (PTT)** с настраиваемой клавишей и мостом к глобальным хоткеям Windows/Linux.
- **Файлы (Server Transfer v2/v3 + P2P v2):**
  - Клиентское шифрование чанками по 4 MiB (`XChaCha20-Poly1305`), **докачка чанков v3** через `GET /api/files/{upload_id}/status`, живые прогресс-бары загрузки и скачивания в чате и `FilesPanel`.
  - Автоматическое сжатие крупных изображений перед отправкой и сохранение `file_width` / `file_height` внутри E2EE-конверта (нулевой layout shift в `VirtualizedMessageList`).
- **Kanban v2:** комментарии (`/api/kanban/{id}/comments`), чек-листы подзадач, дедлайны с индикацией просрочки, теги и фильтрация, E2EE-вложения на карточках, создание задачи из контекстного меню сообщения и кликабельные deep-links `#kanban:<task_id>`.
- **Тамагочи и мониторинг:** графики Ping RTT (ms), Доступности (%) и Потери пакетов (%) в реальном времени; сравнение версий клиент/сервер (жёлтая каска + уведомление об обновлении → белая после обновления); счётчик неудачных SSH-попыток (с запуска сервера / всего, из read-only auth-лога).

---

## 6. Серверная часть (API, БД и MCP UX v2)

### 6.1. Ключевые таблицы SQLite
- `users`, `devices`, `sessions`, `invites`, `room_keys`, `channels`, `messages`, `receipts`, `blobs`, `soundpad`, `whiteboard_elements`
- `kanban_tasks` (с `due_at`, `tags_json`, `checklist_json`, `attachments_json`), `kanban_comments`, `kanban_events`, `poll_votes`
- `push_tokens` (с `installation_id` для дедупликации Firebase Installations)
- `mcp_api_keys` (с `e2ee_pubkey`), `mcp_key_room_keys`, `bots` (с `has_client_e2ee_key`)
- `audit_logs`, `totp_recovery_codes`, `webauthn_credentials`, `server_counters`

### 6.2. Ключевые эндпоинты
- Auth & Security: `POST /api/setup`, `GET /api/auth/prelogin`, `POST /api/auth/challenge`, `POST /api/auth/login`, `POST /api/auth/verify-totp`, `POST /api/auth/login-totp` (поддерживает recovery codes), `POST /api/auth/recovery-codes`, `POST /api/auth/webauthn/register/{begin,finish}`, `POST /api/auth/webauthn/login/{begin,finish}`, `GET/DELETE /api/auth/webauthn/credentials`, `PUT /api/users/me/pqc-key`.
- Chat, Polls & Files: `GET /api/messages`, `GET/POST /api/messages/{id}/poll-votes`, `POST /api/files`, `GET /api/files/{upload_id}/status`, `PUT /api/files/{upload_id}/chunks/{index}`, `POST /api/files/{upload_id}/complete`, `GET/DELETE /api/files/{blob_id}`.
- Kanban: `GET/POST /api/kanban`, `PATCH/DELETE /api/kanban/{id}`, `GET/POST/DELETE /api/kanban/{id}/comments`.
- Admin & Monitoring: `GET /healthz`, `GET /api/status`, `GET /api/metrics`, `GET /api/admin/metrics/prometheus`, `GET /api/admin/audit-logs`, `POST /api/admin/mcp-keys/{id}/room-keys`.
- WebSocket (`WSS /ws`): чат, реакции, опросы (`msg.poll.vote`), P2P-сигналинг (`signal`), SFU (`sfu.join`, `sfu.offer`, `sfu.answer`, `sfu.ice`, `sfu.leave`), whiteboard, shared media, event-driven подписка ботов через `POST /api/mcp/ws-ticket`.

### 6.3. MCP UX v2 (1-токен Zero-Knowledge E2EE)
- **Составной токен `hcmcp2_<key_id>_<auth_secret>.<x25519_seed>`:** содержит auth-секрет и локальный X25519-сид в одном токене. `cmd/mcp` и `cmd/kanban-bot` отрезают `.seed` локально и **никогда** не отправляют приватный сид на сервер; серверный `POST /mcp` при получении `hcmcp2_` по HTTP отвечает `400 Bad Request` (fail-closed + аудит).
- **2-параметровая настройка:** клиенту нужны только `HYPERCORD_URL` и `HYPERCORD_MCP_KEY` (поддерживаются также `--url` / `--key`).
- **Мультиэпоховый кеш:** `cmd/mcp` запрашивает обёрнутые `room_keys_list`, расшифровывает все эпохи локально, автообновляет кеш при ротации и прозрачно переписывает схему инструментов (`text` + `#channel` / `@username`).
- **Протокол:** Streamable HTTP `2025-03-26` (с обратной совместимостью `2024-11-05`), диагностический инструмент `mcp_whoami`, slash-команды ботов (`/task`, `/kanban`, `/remind`, `/help`).
