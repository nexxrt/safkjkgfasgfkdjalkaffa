# HyperCord — Техническая спецификация (`SPEC.md`)

## 1. Цель и рамки

Приватное приложение для общения небольшой доверенной группы (изначально **2 человека**, с возможностью расширения до **10 пользователей**): чат, голосовые звонки, видео, демонстрация экрана и передача файлов.

Приоритеты по убыванию: **приватность (E2EE)**, **удобство для пользователя**, **минимальная нагрузка на VPS**, надёжность.

**Целевые платформы и очередность разработки:**
- **Этап MVP (сейчас):** клиент **Windows** (`.exe`), сервер запускается локально на Windows (нативно или в Docker) для разработки и тестирования, но полностью готов к переносу на **Ubuntu Linux VPS** (Docker Compose + Caddy + coturn).
- **Следующие этапы:** клиент **Linux** (X11 / Wayland+PipeWire) и **Android** (`.apk`, FCM / фоновый сервис).
- **Исключено из проекта:** iOS, macOS, веб-версия в браузере, публичная регистрация, боты, стикеры.

**Модель «2 → 10 пользователей»:**
- В системе одна «комната» (приватный сервер) с ролями `admin` и `member`, лимит участников задаётся в `.env` (`MAX_USERS=10`).
- У каждого пользователя может быть несколько устройств (ПК, ноутбук, в будущем смартфон).

---

## 2. Архитектура

```text
 ┌────────────┐      WSS (сигналинг, чат, события)      ┌────────────┐
 │  Клиент A  │ ◄──────────────────────────────────────► │            │
 │ (Flutter)  │      HTTPS (файлы, бандлы, API)          │  Go-сервер │
 └─────┬──────┘                                          │ + SQLite   │
       │                                                 │ + storage  │
       │  WebRTC P2P / Mesh (SRTP/DTLS):                 └─────┬──────┘
       │  голос, видео, экран, DataChannel-файлы               │
       │   (fallback через TURN, если P2P невозможен)    ┌─────┴──────┐
       ▼                                                 │   coturn   │
 ┌────────────┐                                          └────────────┘
 │  Клиент B  │                                          ┌────────────┐
 │  (... N)   │                                          │   Caddy    │ TLS (Ubuntu VPS)
 └────────────┘                                          └────────────┘
```

Компоненты на Ubuntu VPS (`docker-compose.yml`):
- **Caddy:** автоматический TLS (Let's Encrypt), reverse proxy на Go-сервер.
- **Go-сервер:** WebSocket-сигналинг, хранение зашифрованных сообщений, связок ключей и файлов, выдача TURN-кредитов.
- **SQLite:** метаданные, пользователи, устройства, зашифрованные сообщения (`modernc.org/sqlite`, без CGO).
- **coturn:** STUN всегда, TURN как fallback (`use-auth-secret`).

**Топология медиа (2 → 10 пользователей):**
- Для **2–4 участников** используется **P2P Full Mesh** (минимальная нагрузка на VPS).
- В протокол сигналинга сразу закладывается адресация `to_device_id` и `call_id`, чтобы при росте группы (5–10 участников с видео/экраном) можно было подключить встроенный Go-SFU (`pion/webrtc`) или LiveKit без переделки чата, БД и шифрования.

---

## 3. Технологический стек

| Слой | Технология |
| :--- | :--- |
| Клиент | Flutter (stable), Dart |
| State / DI | `flutter_riverpod` |
| WebRTC | `flutter_webrtc` |
| Криптография (клиент) | `sodium_libs` (libsodium: Argon2id, XChaCha20-Poly1305, Ed25519, X25519, BLAKE2b, `secretstream`) |
| Локальное хранилище | `drift` (SQLite) + `flutter_secure_storage` (Windows DPAPI / Linux libsecret / Android Keystore) |
| Сервер | Go 1.22+, `coder/websocket`, `modernc.org/sqlite` |
| Деплой (VPS) | Docker Compose + Caddy + coturn (Ubuntu Linux) |

---

## 4. Упрощённое E2EE и онбординг (без ручного переноса ключей)

Чтобы пользователю не приходилось копировать 32-байтные секреты и сверять 30 цифр при каждом входе:

### 4.1. Регистрация и вход
1. **Первый запуск (Админ):** указывает адрес сервера, одноразовый `SETUP_TOKEN` (из `.env`), придумывает **логин** и **пароль**.
2. **Приглашение (2-й .. 10-й пользователь):** админ нажимает «Пригласить» и получает короткий одноразовый код/ссылку (например, `HC-XXXX-XXXX`, TTL 24 часа). Новый пользователь вводит адрес сервера, инвайт-код, придумывает **логин** и **пароль**.
3. **Вход с нового/второго устройства:** пользователь просто вводит адрес сервера, **логин** и **пароль** — все ключи и история синхронизируются автоматически.

### 4.2. Как это устроено криптографически (Zero-Knowledge для сервера)
1. При регистрации клиент генерирует случайную соль `kdf_salt` (16 байт) и выводит из пароля мастер-ключ **KEK** (`Key Encryption Key`, 32 байта) через **Argon2id**.
2. Клиент генерирует личные ключи пользователя:
   - `auth_keypair` (**Ed25519**) — для аутентификации на сервере;
   - `identity_keypair` (**X25519**) — для получения ключей комнаты (`crypto_box_seal`).
3. Клиент шифрует `auth_seed` и `identity_sk` (а также известные ключи комнаты) ключом **KEK** (`XChaCha20-Poly1305`) и сохраняет зашифрованный блоб `enc_key_bundle` на сервере.
4. Сервер хранит только `username`, `kdf_salt`, `auth_pubkey`, `identity_pubkey` и `enc_key_bundle`. Пароль на сервер **никогда не отправляется**.
5. При входе с нового устройства клиент запрашивает `kdf_salt` и `enc_key_bundle` по `username`, считает **KEK** из пароля, расшифровывает связку ключей локально и подписывает `challenge` сервера ключом `auth_sk`.


**Параметры реализации Bundle v2:** Argon2id v1.3, UTF-8 байты пароля без нормализации, salt 16 байт, memory 64 MiB, iterations 3, parallelism 1, KEK 32 байта; пароль — 12–128 Unicode scalar values. Для новых регистраций сервер требует `bundle_version: 2` и пустой `sync_key`. Сервер хранит только соль и зашифрованный bundle.

**Миграция Bundle v1:** при первом входе обновлённый клиент получает legacy `sync_key` только для v1-аккаунта, расшифровывает bundle, выводит KEK из нового пароля, перешифровывает bundle и отправляет `bundle_version: 2`. Сервер атомарно очищает `sync_key`; последующие входы v2 его не возвращают.

**Локальное хранение:** Windows-клиент может сохранять KEK только в DPAPI-backed `flutter_secure_storage`. Web-клиенты держат KEK в памяти вкладки и требуют повторного входа после перезагрузки; plaintext KEK не сохраняется в localStorage или конфигурации приложения.

### 4.3. Ключи комнаты и эпохи (`key_epoch`)
- Для шифрования сообщений и метаданных файлов в комнате используется симметричный ключ `room_key` (32 байта) с номером эпохи `epoch` (начиная с `1`).
- Из `room_key` через `HKDF` / `crypto_kdf` выводятся:
  - `msg_key` — шифрование текста (`XChaCha20-Poly1305`);
  - `file_key` — шифрование метаданных файлов;
  - `signal_key` — шифрование и аутентификация WebRTC-сигналинга (защита от MITM сервером);
  - `safety` — опциональный код безопасности (6×5 цифр) в «Настройки → Безопасность».
- **Добавление нового участника:** любой онлайн-участник (или админ) заворачивает актуальный `room_key` (и при необходимости прошлые эпохи) публичным `identity_pubkey` нового пользователя (`crypto_box_seal`) и отправляет на сервер в таблицу `room_keys`.
- **Удаление участника:** админ удаляет пользователя и генерирует новую эпоху `epoch + 1`, зашифрованную только для оставшихся участников. Старая история у оставшихся сохраняется.

---

## 5. Функциональные требования

- **Чат:** текст (UTF-8, до 16 КБ) с padding до 256 байт, статусы доставки/прочтения, редактирование, физическое удаление на сервере, reply, индикатор «печатает», локальный поиск по расшифрованной истории.
- **Голосовые звонки и видео:** WebRTC P2P (TURN как fallback), выбор микрофона/динамика/камеры на Windows/Linux, переключение `relay-only`, индикатор RTT/потерь/P2P-TURN, ICE restart.
- **Демонстрация экрана:** выбор экрана или окна на Windows/Linux, пресеты «Текст» (1080p, 5–15 fps) и «Видео» (720p–1080p, 30 fps), одновременная работа с веб-камерой, best-effort системный звук.
- **Файлы P2P (protocol v2):** отдельный упорядоченный DataChannel; явное подтверждение получателя до передачи; HKDF-SHA-256-derived per-transfer subkey (HKDF salt binds the transfer ID); XChaCha20-Poly1305 для каждого чанка с AAD, включающим transfer ID и offset; чанки 48 КиБ; строгая проверка размера/порядка/тега; ограничение 256 МиБ; 4 КиБ лимит control-сообщений по UTF-8 байтам; backpressure и таймауты; bounded replay cache на 4096 ID без eviction в течение жизни client service/page, включая logout и смену ключа комнаты (при заполнении новые передачи fail closed до перезапуска клиента); collision-safe filename и подтверждение только после локального сохранения/создания Blob. Версия v1 и plaintext downgrade запрещены. Докачка намеренно отложена до отдельной версии протокола: v2 принимает только последовательный полный файл.
- **Файлы через сервер:** клиентское шифрование до загрузки, независимо аутентифицированные чанки XChaCha20-Poly1305 по 4 МБ, потоковое чтение/шифрование/загрузка и потоковая расшифровка/сохранение, общая квота (по умолчанию 20 ГБ), лимит одного файла (по умолчанию 4 ГБ) и TTL (30 дней). Новые вложения используют server file transfer v2; legacy v1 доступен только для чтения и ограничен 256 МиБ из-за единого AEAD-пакета. См. `docs/protocols/SERVER_FILE_TRANSFER_V2.md`.
- **Windows UX:** системные уведомления, сворачивание в трей, сохранение размера/позиции окна, светлая/тёмная/системная тема.

**P2P v2 compatibility:** Web и Flutter должны обновляться согласованно. Старый клиент без `version: 2` получит отказ; fallback на v1/незашифрованную передачу запрещён. AEAD-тег каждого чанка вместе с AAD `transfer-id + offset`, непрерывными offset и точным итоговым размером заменяет отдельный сетевой BLAKE2b checksum: криптографическая целостность каждого принятого байта уже проверяется до сборки файла. 48 КиБ выбраны так, чтобы 8-байтовый offset, 24-байтовый nonce и 16-байтовый tag оставляли SCTP-сообщение ниже стандартного лимита 65 536 байт. См. `docs/protocols/P2P_FILE_TRANSFER_V2.md`.

---

## 6. Серверная часть (API и БД)

### 6.1. SQLite-схема
- `users (user_id, username, role, kdf_salt, auth_pubkey, identity_pubkey, enc_key_bundle, created_at, disabled)`
- `devices (device_id, user_id, device_name, push_platform, push_token, created_at, last_seen_at, revoked)`
- `invites (code_hash, created_by, role, expires_at, used_by, used_at)`
- `room_keys (epoch, user_id, encrypted_room_key, granted_by, created_at)`
- `messages (seq, message_id, sender_user_id, sender_device_id, key_epoch, ciphertext, nonce, created_at, edited_at, deleted, expires_at)`
- `receipts (message_id, user_id, delivered_at, read_at)`
- `blobs (blob_id, uploader_user_id, size, status, chunk_count, created_at, expires_at)`

### 6.2. HTTP & WebSocket
- `GET /healthz`
- `POST /api/setup` — регистрация первого админа по `SETUP_TOKEN`
- `GET /api/auth/prelogin?username=...` — получить `kdf_salt` и `enc_key_bundle` (защита от перебора по IP)
- `POST /api/auth/challenge` & `POST /api/auth/login` — вход по подписи Ed25519 → `session_token`
- `POST /api/register` — регистрация нового пользователя по инвайт-коду
- `POST /api/invites` — создание инвайта (админ)
- `GET /api/room/members` & `GET /api/room/keys` & `POST /api/room/keys` — участники и зашифрованные эпохи ключей
- `DELETE /api/users/{id}` — отзыв/удаление участника (админ)
- `GET/DELETE /api/devices...` — список активных устройств текущего пользователя и отзыв только принадлежащего ему устройства; отзыв удаляет все его сессии, push-регистрацию и отключает соответствующий WebSocket
- `GET /api/messages?channel_id=...&before_seq=...|after_seq=...&limit=...` — постраничная история в пределах ACL канала; `after_seq` возвращает более новые сообщения, курсоры нельзя комбинировать.
- `POST/PUT/GET/DELETE /api/files...` — чанковая загрузка/скачивание зашифрованных файлов
- `GET /api/turn` — временные TURN-кредиты
- `WSS /ws` — сигналинг (`signal`), чат (`msg.send`, `msg.new`, `msg.accepted`, `msg.rejected`, `msg.uncertain`, `msg.edit`, `msg.delete`, `msg.ack`, `msg.sync`), `typing`, `presence`, `room.key_needed`, `file.p2p.request`.

Для `msg.send` клиент, которому требуется подтверждение фиксации, передаёт UUID в envelope `id`, совпадающий с `payload.message_id`; несовпадение отклоняется. Сервер отправляет `msg.accepted` с тем же `id`, `message_id` и `seq` только после успешного `InsertMessage`; ошибки валидации и конфликт повторного использования ID дают `msg.rejected`, а неразрешимая ошибка хранилища — `msg.uncertain`, поскольку результат commit может быть неоднозначным. Точный повтор уже зафиксированного сообщения (тот же ID, владелец/устройство, канал, epoch, ciphertext, nonce и срок действия) идемпотентно возвращает исходный `seq` без повторной рассылки события или push-уведомления. Повторное использование ID с иным содержимым/владельцем отвергается. Post-commit `msg.new` с совпадающим `message_id` также является доказательством фиксации. Таймаут или разрыв соединения после отправки означает неопределённый результат, а не отказ: отправитель не должен удалять связанный file blob при неопределённом результате. Старые клиенты без envelope `id` сохраняют прежнее fire-and-forget поведение.

### 6.3. Server-mediated encrypted file attachments

New server-mediated attachments use the independently authenticated, chunked XChaCha20-Poly1305 format documented in [Server File Transfer v2](docs/protocols/SERVER_FILE_TRANSFER_V2.md). The file key and format metadata are carried inside the encrypted chat message. Each AEAD packet maps to one bounded 4 MiB HTTP upload chunk; clients stream encryption and decryption rather than buffering complete files. Legacy v1 attachments remain read-only compatible under a 256 MiB in-memory limit. This format is separate from P2P DataChannel v2.

### 6.4. MCP Server и чат-боты (Zero-Knowledge E2EE)

- **Транспорты:** встроенный HTTP JSON-RPC 2.0 endpoint `POST /mcp` (управляется `MCP_ENABLED`, по умолчанию `true`) и `stdio`-клиент `server/cmd/mcp` (`HYPERCORD_URL`, `HYPERCORD_MCP_KEY`).
- **Аутентификация по ключу:** таблица `mcp_api_keys` хранит только `SHA-256` хеш (`key_hash`) и префикс ключа (`hcmcp_<8hex>_<secret>`), скоупы (`kanban:*`, `chat:*`, `channels:*`, `users:*`, `bots:*`, `whiteboard:*`, `files:*`, `soundpad:*`, `fx:trigger`, `platform:read`, `keys:admin`), опциональное ограничение `allowed_channels`, срок действия и отзыв. Ключи принимаются только через заголовки `Authorization: Bearer` или `X-MCP-API-Key` (запрещены в query string).
- **Чат-боты:** таблица `bots` и флаг `users.is_bot = 1` с отдельной квотой `MAX_BOTS`. Бот-аккаунты не могут входить через пользовательские эндпоинты (`prelogin`, `challenge`, `login`, `verify-totp`, `login-totp`), обладают собственным X25519 `identity_pubkey` для получения `room_keys` и действуют строго в рамках `allowed_channels` и скоупов.
- **E2EE-инвариант:** серверный `POST /mcp` не получает plaintext сообщений и `room_key` — чат-инструменты оперируют зашифрованными конвертами (`ciphertext`, `nonce`, `key_epoch`). При локальном указании `HYPERCORD_ROOM_KEY` клиент `cmd/mcp` шифрует/расшифровывает сообщения локально на стороне клиента (`internal/e2ee`, XChaCha20-Poly1305 + `hc_msg01:1`).
