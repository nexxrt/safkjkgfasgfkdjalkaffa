# HyperCord Plugins SDK & Developer Guide (API v2.0)

Эта директория содержит всё необходимое для создания, валидации и установки плагинов (модулей) для **HyperCord v2.3+**, а также структурированную инструкцию для людей и ИИ-агентов.

---

## 1. Архитектура и виды плагинов

Целевые архитектурные границы и условия приёмки описаны в [ARCHITECTURE_BOUNDARIES.md](../docs/ARCHITECTURE_BOUNDARIES.md). Ограничения `builtin` и скомпилированные обработчики ниже отражают текущую реализацию API 2.0, а не допустимые исключения в целевой архитектуре.

HyperCord поддерживает три вида модулей (`kind`) и две области установки (`install_scope`):

| `kind` | Где работает | Кто может установить | Что может делать |
| :--- | :--- | :--- | :--- |
| **`client`** | Только клиент (Web / Desktop / Android WebView) | **Любой пользователь** (локально на своё устройство, при праве `can_install_client_plugins`) **или администратор** (на сервер для всех) | Декларативный UI (`modal`, `panel`, `widget`, `rail`), локальное хранилище `storage:module`, подписка на события `events:subscribe`, кнопка на левой панели, команды в Command Palette |
| **`server`** | Только сервер | Только **администратор** (`POST /api/modules`) | Изолированное KV-хранилище (`server:kv`), публикация событий (`events:emit`), внешние HTTPS-вебхуки с HMAC-SHA256 подписью (`server:webhook`), секреты в `module_secrets` |
| **`hybrid`** | Клиент + Сервер | Только **администратор** (`POST /api/modules`) | Всё вышеперечисленное вместе: декларативный клиентский интерфейс + серверные действия, KV и вебхуки |

> **Примечание о встроенных модулях:** `builtin.whiteboard`, `builtin.kanban`, `builtin.mcp`, `builtin.tamagotchi` защищены от удаления. **Soundpad** (`plugin.soundpad`) с версии v2.3.0 вынесен в обычный удаляемый плагин — его манифест лежит в [`templates/soundpad/manifest.json`](templates/soundpad/manifest.json) и может быть удалён и установлен заново в любой момент.

---

## 2. Структура репозитория `plugins/`

```text
plugins/
├── README.md                          # Эта инструкция (для разработчиков и ИИ-агентов)
├── sdk/
│   ├── manifest.schema.json           # JSON Schema (Draft 2020-12) для manifest.json
│   ├── types.ts                       # TypeScript-типы контракта HyperCord API v2.0
│   └── validate-manifest.mjs          # Zero-dep CLI-валидатор манифестов (Node >= 18)
└── templates/
    ├── client-template/               # Шаблон личного/публичного client-плагина
    ├── server-template/               # Шаблон server-плагина + пример HMAC-вебхука
    ├── hybrid-template/               # Шаблон hybrid-плагина (UI + KV + webhook)
    └── soundpad/                      # Официальный манифест удаляемого plugin.soundpad
```

---

## 3. Быстрый старт (за 2 минуты)

### Шаг 1. Скопируйте нужный шаблон
- Нужен личный/клиентский инструмент (доступный любому пользователю без прав админа) → берите [`templates/client-template/manifest.json`](templates/client-template/manifest.json).
- Нужен серверный обработчик/бот-интеграция с вебхуком → берите [`templates/server-template/`](templates/server-template/).
- Нужен и UI в клиенте, и логика на сервере → берите [`templates/hybrid-template/`](templates/hybrid-template/).

### Шаг 2. Задайте уникальный `id` и поля манифеста
- `id`: только `^[a-z][a-z0-9._-]{1,63}$`. Префикс `builtin.` **зарезервирован** за ядром. Рекомендуемый формат: `community.<name>` или `<author>.<name>`.
- `api_version`: `"2.0"` (проверяется major-совместимость `2.x`).
- `version`: строгий SemVer 2.0.0 (`1.0.0`, `1.2.3-beta.1`).
- `entrypoints.client.view_type`: для сторонних плагинов **всегда `"declarative"`** (`"builtin"` разрешён только ядру и `plugin.soundpad`).

### Шаг 3. Проверьте манифест валидатором
```bash
node plugins/sdk/validate-manifest.mjs plugins/templates/client-template/manifest.json
# Или проверьте сразу все шаблоны:
node plugins/sdk/validate-manifest.mjs plugins/templates
```

### Шаг 4. Установите плагин в HyperCord
- **Обычный пользователь (личный `client`-плагин):** откройте «Плагины» → кнопка **`+`** → включите «Вставить полный JSON-манифест вручную» → вставьте `manifest.json` → «Установить себе».
- **Администратор (на сервер для всех):** откройте «Плагины» → кнопка **`+`** → выберите «На сервере (для всех)» → вставьте JSON → «Создать», либо отправьте `POST /api/modules` с телом `{"manifest": <JSON>}` и заголовком `Authorization: Bearer <admin_jwt>`.

---

## 4. Матрица прав (`permissions`)

Запрашивайте **минимально необходимый** набор прав:

| Право | `client` | `server` | `hybrid` | Назначение |
| :--- | :---: | :---: | :---: | :--- |
| `ui:rail` | ✅ | ❌ | ✅ | Разрешает закрепление плагина на левой панели |
| `ui:command_palette` | ✅ | ❌ | ✅ | Добавляет команду открытия в `Ctrl+K` |
| `ui:message_action` | ✅ | ❌ | ✅ | Контекстное действие над сообщением |
| `ui:settings_tab` | ✅ | ❌ | ✅ | Вкладка настроек (для системных интеграций) |
| `storage:module` | ✅ | ❌ | ✅ | Изолированное клиентское `localStorage` (`hc_mod_v2:<len>:<id>:`) |
| `events:subscribe` | ✅ | ✅ | ✅ | Подписка на события EventBus |
| `channels:read`, `messages:read`, `voice:read`, `files:read`, `telemetry:read` | ✅ | ✅ | ✅ | Чтение соответствующих данных Core |
| `channels:write`, `messages:write`, `files:write` | ✅* | ✅ | ✅ | Запись через разрешённые контракты Core (*на локальном `client`-плагине без сервера запрещены) |
| `events:emit` | ❌ | ✅ | ✅ | Публикация событий `mod.<id>.*` на серверный EventBus |
| `server:kv` | ❌ | ✅ | ✅ | Изолированное SQLite KV-хранилище (квота: 256 ключей, 1 МБ, до 64 КБ на значение) |
| `server:webhook` | ❌ | ✅ | ✅ | Исходящий HTTPS-вебхук на `entrypoints.server.webhook_url` |
| `server:routes`, `server:ws`, `mcp:tools` | ❌ | ✅ | ✅ | Зарезервированы для скомпилированных Go-обработчиков |

---

## 5. Встроенные серверные действия, KV, EventBus и Webhooks

### Встроенные действия (`entrypoints.server.actions`)
Для `server` и `hybrid` модулей ядро HyperCord из коробки обслуживает:
- `ping` — проверка доступности и версии модуля.
- `kv.set`, `kv.get`, `kv.list`, `kv.delete` — работа с изолированным KV (требует `server:kv`). Scope: `"global"` или `"me"`.
- `event.emit` — публикация события `mod.<module_id>.*` с аудиторией `self | admins | channel | room | server_only` (требует `events:emit`).
- Любое пользовательское имя действия из `entrypoints.server.actions` проксируется на `entrypoints.server.webhook_url` (если задан и выдано право `server:webhook`).

### Безопасность Webhooks (HTTPS + SSRF + HMAC-SHA256)
- `webhook_url` обязан быть публичным **`https://`** URL без встроенных учётных данных. Ядро блокирует `localhost`, loopback, RFC1918, link-local, metadata IP и перепроверяет DNS/редиректы против SSRF.
- Храните секреты через `PUT /api/modules/{id}/secrets` (никогда не вписывайте `default` для полей `secret: true` в `manifest.json`!).
- Если для модуля задан секрет `webhook_secret`, HyperCord подписывает тело запроса заголовками:
  - `X-HyperCord-Timestamp: <unix_seconds>`
  - `X-HyperCord-Signature: sha256=<hex(HMAC_SHA256(webhook_secret, timestamp + "." + raw_body))>`
- Пример проверки подписи смотрите в [`templates/server-template/server.mjs`](templates/server-template/server.mjs).

---

## 6. Инструкция для ИИ-агентов (AI Agent Playbook)

Если вы (ИИ-агент) пишете плагин для HyperCord по запросу пользователя, соблюдайте следующий алгоритм без исключений:

1. **Определите тип (`kind`) и область установки:**
   - Если плагин нужен конкретному пользователю без правок Go-бэкенда и без внешнего сервера → используйте `kind: "client"` (пользователь сможет установить его сам в один клик).
   - Если требуется общее хранилище команды (`server:kv`) или внешний обработчик (`server:webhook`) → используйте `kind: "hybrid"` (с UI) или `kind: "server"` (без UI); предупредите, что установку на сервер делает администратор.
2. **Проверьте строгие инварианты манифеста:**
   - `id` соответствует `^[a-z][a-z0-9._-]{1,63}$` и **НЕ** начинается с `builtin.`.
   - `api_version` строго `"2.0"`, `version` строго SemVer (`1.0.0`).
   - `entrypoints.client.view_type` строго `"declarative"`, `declarative_markdown` ≤ 8192 символов.
   - Все `permissions` соответствуют матрице для выбранного `kind` (для локального `client` запрещены `server:*`, `events:emit`, `mcp:tools`, `*:write` и `secret: true` в `settings_schema`).
   - Каждый `client.actions[].server_action` объявлен в `entrypoints.server.actions`, а каждый `event_topic` начинается строго с `"mod.<id>."`.
   - Для `secret: true` полей в `settings_schema` тип строго `"string"` и поле `default` **отсутствует**.
   - **E2EE-инвариант:** плагин никогда не должен запрашивать или пересылать plaintext E2EE-ключей, recovery-фраз, TOTP-секретов или JWT-токенов на сторонние вебхуки.
3. **Провалидируйте результат командой:**
   ```bash
   node plugins/sdk/validate-manifest.mjs <path/to/manifest.json>
   ```
   Не передавайте манифест пользователю, пока валидатор не вернёт код выхода `0` (`OK`).
4. **Приложите краткую инструкцию установки:** готовый JSON-манифест + если это `server`/`hybrid` с вебхуком, перечислите переменные окружения (`WEBHOOK_SECRET`) и команду запуска обработчика.
