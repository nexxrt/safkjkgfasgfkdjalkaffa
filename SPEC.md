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

---

## 7. Архитектура HyperCord v2.0 (Модули, Голосовые каналы SFU и UI-интеграция)

### 7.1. Разделение Core и Modules (API v2.0)

**Нормативные границы (этап 0):** [ARCHITECTURE_BOUNDARIES.md](docs/ARCHITECTURE_BOUNDARIES.md). Встроенные функции ниже описывают текущее состояние v2.3.0, а не достигнутую изоляцию: все прикладные модули должны стать отдельными пакетами с едиными контрактами. Существующий API 2.0 сохраняется.

- **Core (неотключаемое ядро):** текстовые каналы, приватные личные сообщения (`dm`, строгий 2-сторонний ACL, недоступный третьим лицам включая администраторов), прямые P2P 1-на-1 звонки, многопользовательские голосовые каналы (Go-SFU), защищённый обмен файлами (Server v2/v3 + P2P DataChannel v2), аутентификация и E2EE-инфраструктура.
- **Встроенные модули** (предустановлены и включены по умолчанию, отключаемы администратором без возможности случайного удаления, защищены серверным `requireModuleEnabled` с ответом `503 Service Unavailable` при отключении):
  - `builtin.whiteboard` (`hybrid`) — совместная доска (`/api/whiteboard`, WS `wb.*`).
  - `builtin.kanban` (`hybrid`) — доска задач (`/api/kanban*`, WS `kanban.updated`).
  - `builtin.mcp` (`hybrid`) — Streamable HTTP MCP (`/mcp`), управление ключами и ботами (`/api/admin/mcp-keys*`, `/api/bots*`, `/api/mcp/ws-ticket`); все 62 инструмента сохраняют совместимость без ручного управления `room_key` / `key_epoch` в штатных сценариях (`cmd/mcp` скрывает низкоуровневые поля шифрования при активном E2EE).
  - `builtin.tamagotchi` (`hybrid`) — интерактивный питомец и монитор сервера.
- **Устанавливаемые сторонние модули (`client` | `server` | `hybrid`):**
  - Единый манифест (`api_version: "2.0"`), SemVer-версионирование, проверка зависимостей (`dependencies`) и запрет удаления/отключения при активных зависимых модулях.
  - Явные гранулярные разрешения (`events:*`, `channels:*`, `messages:*`, `voice:read`, `files:*`, `ui:*`, `storage:module`, `server:kv`, `server:routes`, `server:ws`, `server:webhook`, `mcp:tools`, `telemetry:read`).
  - Изолированное хранилище (`module_kv` с квотой 1 МиБ/модуль и `global` / `user:<id>` областями на сервере; префикс `hc_mod_<id>__` на клиенте), централизованная шина событий (`EventBus` на сервере и клиенте), SSRF-защищённый webhook-клиент (`newSafeHTTPClient`, блокировка приватных/loopback/link-local диапазонов и редиректов).
  - API управления модулями: `GET/POST /api/modules`, `GET/PUT/DELETE /api/modules/{id}`, `PATCH /api/modules/{id}/state`, `PUT /api/modules/{id}/settings`, `GET/PUT/DELETE /api/modules/{id}/kv/{key}`, `POST /api/modules/{id}/actions/{action}`, `POST /api/modules/{id}/events`, `GET /api/modules/events`.
  - Хранение состояния в SQLite: таблицы `modules`, `module_kv`; каналы расширены идемпотентными миграциями (`channels.kind`, `channels.max_participants`, `channels.dm_peer_key`).

### 7.2. Многопользовательские голосовые каналы (Go-SFU) и правило одной активной сессии
- **Голосовые каналы (`kind = "voice"`, по умолчанию создаётся «Гостиная» `voice-general`, лимит 2–10 участников):**
  - Подключение в один клик без вызова и ожидания ответа, свободное переключение между комнатами и выход.
  - Используют встроенный Pion Go-SFU (`server/internal/sfu`) с первого участника (`room_<channel_id>`), поддерживают ренегоциацию клиент→сервер (`sfu.offer` → `sfu.answer`) для включения/выключения камеры, демонстрации экрана и ICE restart, а также проброс RTCP PLI/FIR от подписчиков к публикаторам.
  - Авторитетное серверное состояние присутствия (`GET /api/voice/rooms`, WS `voice.snapshot`, `voice.join`, `voice.leave`, `voice.state`, `voice.speaking`, `voice.room_update`, `voice.evicted`, `voice.key_dist`), мгновенная проверка ACL канала и принудительное выселение (`voice.evicted`) при отзыве прав или удалении канала.
  - Media E2EE v4 поверх SFU: сервер пересылает только непрозрачные зашифрованные RTP-пакеты; при изменении состава комнаты инициируется ротация ключа медиа-сессии через `voice.key_dist` (с ограниченным grace-окном при входе нового участника и немедленным отзывом старого ключа при выходе участника).
- **Правило одной активной голосовой сессии:**
  - Входящий прямой P2P-звонок во время нахождения в голосовой комнате показывает уведомление и рингтон **без** отключения от комнаты.
  - Принятие входящего P2P-звонка (или совершение исходящего P2P-звонка) чисто завершает текущую голосовую сессию (`voice.leave` + `sfu.leave`), уведомляет пользователя и устанавливает прямое P2P-соединение.
  - Завершение P2P-звонка переводит пользователя в состояние покоя **без** автоматического возврата в прежнюю голосовую комнату.
- **Прямые P2P 1-на-1 звонки:** сохранены полностью без регрессий (прямой `RTCPeerConnection`, coturn fallback, Media E2EE v4, прямой `RTCDataChannel("files")`).

### 7.3. Единый UI на базе HTML-шаблона
- Web-клиент (`web/src/components/template/`) интегрирует оригинальную CSS-архитектуру, встроенные шрифты Geist 1.9.2 WOFF2, 31-символьный SVG-спрайт, режимы раскладки (`team` / `focus` / `tabs`), полупрозрачные Studio `graphite` диалоги, встроенную и перетаскиваемую магнитную PiP-поверхность звонка, панель управления модулями и живую синхронизацию со всеми API/WS/E2EE-подсистемами HyperCord.
