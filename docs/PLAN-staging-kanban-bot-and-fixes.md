# PLAN: Staging `gazenwagen.nexxrt.com`, Fix 4 Kanban Bugs, and Kanban History Bot

## 1. Исходная формулировка владельца
- Создать бота, который будет писать историю изменений задач Kanban (ключ доступа выдан через админку, логирование в отдельный канал `#kanban-log` с `silent: true`, поэтапно + трекинг автора `updated_by`/`kanban_events`, запуск в отдельном Docker-контейнере на VPS + `room_keys_list` в MCP для автоматического получения E2EE-ключа).
- Поднять тестовый прод на поддомене `gazenwagen.nexxrt.com` (общая БД и backend с `hc.nexxrt.com`, отдельная клиентская часть до мержа в `main`, ненавязчивая плашка `STAGING` только на `gazenwagen.nexxrt.com`, локальный скрипт деплоя).
- Исправить 4 бага из Kanban на тестовом проде и выкатить на `gazenwagen.nexxrt.com` для проверки перед релизом в `main`:
  1. `31fef7ce` — настройки профиля остаются от старого аккаунта при входе в другой аккаунт.
  2. `5bccc96b` — картинка и текст не отправляются вместе; при отправке картинка может теряться.
  3. `f5acd1fe` — дублирующиеся галочки прочитанности слева у сгруппированных сообщений.
  4. `116c7a30` — часто прыгает баннер переподключения WebSocket.

## 2. Критерии приёмки
1. `https://gazenwagen.nexxrt.com/` отдаёт отдельную статику Web-клиента (`/opt/hypercord-staging/web`), а `/api/*`, `/ws`, `/mcp`, `/healthz`, `/captcha` проксируются в общий `server:8080`; `https://hc.nexxrt.com/` и автодеплой `remote-deploy.sh` работают без изменений.
2. На `gazenwagen.nexxrt.com` отображается индикатор `STAGING`, на `hc.nexxrt.com` — нет.
3. Все 4 бага из Kanban исправлены и покрыты unit/регрессионными тестами в `web/src/lib/*.test.ts`.
4. Сервер записывает `kanban_tasks.updated_by` и `kanban_events` для всех мутаций Kanban (REST + MCP) и предоставляет MCP-инструменты `kanban_list_events` и `room_keys_list` (строго только ключи вызывающего актора).
5. Демон `server/cmd/kanban-bot` упакован в `Dockerfile` (`/app/hypercord-kanban-bot`, проверяется `scripts/verify_oci_platforms.py`), локально расшифровывает E2EE-ключи через `room_keys_list`, читает события (с fallback на diff задач), форматирует историю на русском с автором и шлёт через `chat_send_message` с `silent: true` и идемпотентным `message_id`.
6. Все проверки (`gofmt`, `go vet`, `go test -race ./...`, `govulncheck`, `npm run typecheck`, `npm test`, `npm run build`, `python -m unittest discover -s scripts/tests`, `gitleaks`) зелёные; исправленный Web-клиент выложен и проверен на `https://gazenwagen.nexxrt.com`.

## 3. Статус шагов
- [x] Синхронизирован локальный `main` с `origin/main` (`v1.4.0` / `23ea468`), создана ветка `feat/staging-kanban-bot-and-fixes`.
- [x] Настроен тестовый прод `gazenwagen.nexxrt.com` на VPS (`deploy-caddy-1` монтирует `/opt/hypercord-staging:/srv/gazenwagen-staging:ro`, общие `/api/*`, `/ws`, `/mcp`, `/healthz`, `/captcha`).
- [x] Исправлены 4 бага из Kanban (`31fef7ce`, `5bccc96b`, `f5acd1fe`, `116c7a30`) + добавлена плашка `STAGING` + скрипт `scripts/deploy-staging-web.ps1`.
- [x] Реализованы `kanban_events`, `updated_by`, `kanban_list_events`, `room_keys_list`, `PATCH /api/bots/{id}` `identity_pubkey` и демон `server/cmd/kanban-bot` + `Dockerfile` + `deploy/kanban-bot/`.
- [x] Пройдены локальные проверки (`npm run typecheck`, `npm test` [25 Vitest / 129 tests + 14/14 Node], `npm run build`, `gofmt`, `go vet`, `go test -race` [13 Go packages], `govulncheck`, `scripts/tests` [67/68 on Windows NTFS; `test_repository_file_modes.py` PASS]) и выложена тестовая сборка на `https://gazenwagen.nexxrt.com` (HTTP 200).
- [ ] Проверка тестового прода владельцем на `https://gazenwagen.nexxrt.com`, PR и релиз через Release Please (не мержить в `main` до подтверждения владельца).

## 4. Непроверенное локально / Следующий шаг
- `test_release_image_promotion_e2e_is_required_in_multiarch_ci` (`scripts/tests/test_release_automation.py:201`) ожидает POSIX executable bit на `.sh` (на Windows NTFS `st_mode & 0o111 == 0`; в Git index mode `100755` подтверждён `test_repository_file_modes.py`). Полная проверка выполняется на Linux CI runner.
- Реальная Docker-сборка и live-запуск контейнера `hypercord-kanban-bot` на VPS: выполнятся после мержа PR и публикации релиза с новым server/bot образом.
- После подтверждения владельцем: открыть PR в `main` (заголовок с prefix `feat(...)` для Release Please) и после релиза развернуть `deploy/kanban-bot/docker-compose.yml` на VPS.
