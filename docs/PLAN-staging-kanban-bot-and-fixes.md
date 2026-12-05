# PLAN: Staging `gazenwagen.nexxrt.com`, Kanban Bug Fixes, Client Modularization, and Kanban History Bot

## 1. Исходная формулировка владельца
- Поднять тестовый прод на поддомене `gazenwagen.nexxrt.com` (общая БД и backend с `hc.nexxrt.com`, отдельная клиентская часть до мержа в `main`, индикатор `STAGING` только на `gazenwagen.nexxrt.com`, локальный скрипт деплоя `scripts/deploy-staging-web.ps1`).
- Реализовать бота `server/cmd/kanban-bot`, пишущего историю изменений задач Kanban в `#kanban-log` с `silent: true`, серверным трекингом `updated_by`/`kanban_events` и автоматическим получением E2EE-ключей через MCP `room_keys_list`.
- Исправить 5 багов и выполнить главную задачу по клиентской части до PR и релиза (не мержить в `main` до проверки владельца), покрыв весь новый функционал дополнительными E2E-тестами:
  1. `31fef7ce` — настройки профиля остаются от старого аккаунта при входе в другой аккаунт.
  2. `5bccc96b` — картинка и текст не отправляются вместе; при отправке картинка может теряться.
  3. `f5acd1fe` — дублирующиеся галочки прочитанности слева у сгруппированных сообщений.
  4. `116c7a30` — часто прыгает баннер переподключения WebSocket.
  5. `001664f7` — баг с отображением, что собеседник печатает сообщение (не передавался `channel_id` в `typing`, из-за чего сервер отбрасывал событие).
  6. `97590a92` (*Клиентская часть*) — декомпозиция и оптимизация монолита `web/src/app/page.tsx` (`9,061` строк) на доменные хуки/компоненты/утилиты, lazy-loading модальных окон и изоляция hot-path перерисовок.

## 2. Критерии приёмки
1. `https://gazenwagen.nexxrt.com/` отдаёт обновлённую статику Web-клиента, а `/api/*`, `/ws`, `/mcp`, `/healthz`, `/captcha` проксируются в общий `server:8080`; `https://hc.nexxrt.com/healthz` остаётся HTTP 200.
2. Индикатор `STAGING` отображается только на `gazenwagen.nexxrt.com`.
3. Все 5 Kanban-багов (`31fef7ce`, `5bccc96b`, `f5acd1fe`, `116c7a30`, `001664f7`) исправлены и покрыты unit + E2E тестами.
4. `web/src/app/page.tsx` декомпозирован на `web/src/hooks/*`, `web/src/components/*`, `web/src/lib/*` (`9,061` -> `1,736` строк), а начальный бандл `page-*.js` уменьшен с `410.9 KB` до `274.4 KB` (`page-66ca759b775c1f26.js`) с вынесенными lazy chunks.
5. `server/cmd/kanban-bot` поддерживает режим `-once` и проверен сквозным Go E2E (`TestKanbanHistoryBotFullE2E`); канальный typing и модульный Web-бандл проверены в `server/e2e/web_e2e_test.go`; клиентские потоки покрыты `web/src/lib/client-e2e-flows.test.ts` и Firefox harness `web/e2e/client-flows/` в `.github/workflows/nightly.yml`.
6. Локальные проверки (`gofmt`, `go vet`, `go test -race`, `govulncheck`, `npm run typecheck`, `npm test`, `npm audit --audit-level=high`, `npm run build`, `gitleaks`) зелёные; ветка `feat/staging-kanban-bot-and-fixes` отправлена в `origin` и готова к PR (без мержа в `main`).

## 3. Статус шагов
- [x] `e1bf50b`, `525f131`, `dfd53d0`: исправлены 4 Kanban-бага, добавлен `STAGING`-индикатор, `scripts/deploy-staging-web.ps1`, `kanban_events`, `room_keys_list`, `server/cmd/kanban-bot` и поднят `gazenwagen.nexxrt.com`.
- [x] `0c10bc6`: исправлен `typing` (`channel_id`), заменены `wsRef.current?.send` на `sendWsEvent`, исправлен offline outbox в `sendTextMessage`, добавлена очистка кэша картинок и `localStorage` при logout.
- [x] `44869c3`: вынесены модальные окна и медиа-компоненты в `web/src/components/{auth,call,chat,modals}/` и `web/src/lib/`, включён lazy-load для `qrcode`, вкладок `SettingsModal` и 8 модалок `page.tsx`.
- [x] `fa98963`: изолированы 60 FPS `MicLevelButton`, 1 Hz `CallDurationTimer`, `ChatComposer` и крупные UI-секции (`AppSidebar`, `ChatHeader`, `FilesPanel`, `CallStage`, `MessageRow`, `TypingIndicatorBar`, `useDragResize`).
- [x] `49e85fd`, `a898a9d`: вынесены доменные хуки (`useAuthSession`, `useCallManager`, `useChatMessages`, `useWebSocketConnection`, `useP2PFileTransfer`, `useTypingIndicator`, `useOutboxAndSync`), `web/src/app/page.tsx` сокращён с `9,061` до `1,736` строк (`page-66ca759b775c1f26.js`: `274.4 KB`).
- [x] `0d9c020`: добавлен `-once` флаг в `server/cmd/kanban-bot`, `TestTypingIndicatorChannelScopedE2E`, `TestWebBuiltBundleServesModularChunksE2E`, `TestKanbanHistoryBotFullE2E`, `web/src/lib/client-e2e-flows.test.ts` и `web/e2e/client-flows/` (подключён в `nightly.yml`).
- [x] Финальная выкладка обновлённого `web/out` на `https://gazenwagen.nexxrt.com` (`/` = 200, `page-66ca759b775c1f26.js` = 200, `/healthz` = 200, `https://hc.nexxrt.com/healthz` = 200) и push ветки `feat/staging-kanban-bot-and-fixes`.
- [ ] Проверка тестового прода владельцем на `https://gazenwagen.nexxrt.com`, открытие и мерж PR в `main`, далее автоматический релиз через Release Please (`v1.5.0`).

## 4. Непроверенное локально / Следующий шаг
- `test_release_image_promotion_e2e_is_required_in_multiarch_ci` (`scripts/tests/test_release_automation.py:201`) падает на Windows NTFS из-за проверки POSIX execute bit (`st_mode & 0o111`), тогда как 67/68 тестов в `scripts/tests` прошли (полная проверка POSIX-прав выполняется на Linux CI runner).
- Браузерный E2E `npm run test:e2e:client-flows` собран локально (`vite build e2e/client-flows`), но headless Firefox + `geckodriver` локально не установлены — прогон в Firefox выполняется workflow `.github/workflows/nightly.yml` на `ubuntu-latest`.
- После проверки на `https://gazenwagen.nexxrt.com` открыть PR `feat/staging-kanban-bot-and-fixes` -> `main` (валидация заголовка `feat(...)` пройдена через `scripts/check_pr_title.py`), дождаться CI и затем развернуть контейнер `deploy/kanban-bot/docker-compose.yml` после релиза образа.
