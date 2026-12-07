# HyperCord v2.2.1 — SFU Transport, Media E2EE & Kanban UI Bugfixes Ledger

## 1. Исходная формулировка владельца
- Исправить голосовые каналы SFU (на проде без шифрования: `Связь временно прервана — переподключение ICE…` и тишина при живой индикации; с шифрованием: `Ошибки расшифровки Media E2EE (1) — ожидание синхронизации ключа`) и P2P с Media E2EE, опираясь на подтверждённые результаты локального стенда (все 6 режимов + VPS `coturn` сработали).
- Исправить все 4 оставшихся бага из Kanban-доски:
  1. `9c47c123-4936-4ff5-b4f9-b5ddd484a5a7` — **Отметки о прочитанных сообщениях**: не лепить на все подряд сообщения в серии и на вложение + подпись отдельно; сделать компактными.
  2. `587320e5-f516-43f3-9b5b-541d02b50d7d` — **модальные окна**: содержимое должно реально адаптироваться при ресайзе; переработать сгруппированные/огромные кнопки плагинов у администратора.
  3. `529e3795-42e8-4836-b509-6cfbc5dc1c95` — **окно звонка**: выровнять демонстрацию экрана (не сбоку слева), починить кнопку раскрытия PiP при демонстрации экрана, убрать попадание свёрнутого окна звонка за шапку канала.
  4. `3903b5c0-6520-47ca-a73e-a117d5302447` — **исчез тамагочи с мониторингом сервера**: вернуть прямо над кнопкой настроек (над аватаркой пользователя); по клику — полный мониторинг + нагрузка RAM; доступно всем пользователям.
- Объединить в единый чистый PR с логическим разделением коммитов и довести до релиза.

## 2. Критерии приёмки
- [x] **SFU Transport & Deploy:**
  - Go-SFU поддерживает single-port UDP mux (`SFU_UDP_PORT`, дефолт `50000` в `docker-compose.yml`), опциональный TCP mux (`SFU_TCP_PORT` / `ICETCPMux`), автоопределение публичного IPv4 через STUN при пустом/`auto` `SFU_NAT_1TO1_IP`, не гоняет серверный SFU через TURN-петлю при наличии прямого публичного mux (если не задан `SFU_FORCE_TURN=true`), задаёт стабильные ICE timeouts (`6s/20s/2s`), логирует выбранную пару кандидатов в `INFO` и шлёт живую `sfu.telemetry` клиенту.
  - Исправлен re-entrant deadlock `m.mu` в `JoinWithLimit` → `resolveICEServers` → `buildSFUICEServers` → `DirectMuxActive`, выявленный на живом 2-peer Edge E2E тесте, и добавлен регрессионный тест `TestManagerDirectMuxConnectsAndReportsTelemetry`.
  - `handleTurn` и `buildSFUICEServers` корректно проверяют `TurnTTLHours > 0` и `TurnTLSPort > 0` + не выдают битый `turns:5349` для `host.docker.internal` / отключённого TLS (`TURN_TLS_ENABLED`).
  - `deploy/docker-compose.yml` публикует UDP/TCP mux порт (`50000`) и пробрасывает `SFU_UDP_PORT` / `SFU_NAT_1TO1_IP` / `SFU_TURN_HOST`; `deploy/coturn/turnserver.conf` расширяет диапазон `49160..49350`; `scripts/install-server.sh` и `.env.example` обновлены.
- [x] **Media E2EE (SFU + P2P):**
  - `web/public/e2ee-worker.js` сохраняет все 15 security-контрактов v4 (`FRAME_VERSION = 4`, fail-closed, immediate leave revocation), добавляет кольцо перекрытия ключей (до 4 эпох в grace-окне), надёжную классификацию `RTCEncodedAudioFrame` при отсутствующем `metadata.mimeType` (WebView2/Vivaldi/mobile), безопасный пропуск 0-байтных DTX-кадров, событие `keySyncNeeded` и живые счётчики для HUD (`18/18` тестов `e2ee-worker.node.mjs` PASS).
  - `useCallManager.ts` + `server/internal/ws/voice.go`:
    - P2P `call.offer`/`call.answer` явно согласуют `mediaKeyEpoch` — обе стороны выводят ключ из одной эпохи `room_keys`.
    - В голосовых каналах лидер выбирается только среди E2EE-участников, эпоха строго монотонна (не сбрасывается на `1` при смене лидера), реализован `voice.key_request` для pull-синхронизации ключа при опоздании или ошибках расшифровки, подгрузка `/api/room/members` при отсутствии `identity_pubkey`, и отзыв ключа при уходе участников.
- [x] **Kanban #1 — Отметки прочтения:**
  - Использование `computeGroupReceiptSeq`: одна компактная отметка (`✓`/`✓✓`, `10px`) на всю последовательную серию сообщений автора (включая связку «вложение + подпись» и серии вложений), исправлен класс `.entry.continuation`.
- [x] **Kanban #2 — Модальные окна и плагины:**
  - Все ресайз-модалки используют flex-column, внутренние скролл-контейнеры тянутся на всю высоту `--layout-height`, `container-type: inline-size` + `@container` перестраивают сетки по ширине окна (подтверждено визуально 2→3 колонки в `#plugins-dialog`), исправлен селектор `html[data-resizing]`.
  - В `PluginsDialog` кнопки администратора перегруппированы в компактные чипы `[● Я]` / `[● Сервер]` + иконки действий без сжатия названия плагина.
- [x] **Kanban #3 — Окно звонка и PiP:**
  - Демонстрация экрана/видео в SFU и P2P занимает всю ширину по центру (`grid-column: 1 / -1`, подтверждено `858px / 858px` у зрителя).
  - Заголовок PiP не переполняется (`min-width: 0`, ellipsis, компактные кнопки, не перекрывается `.grip-window-east`) — `#call-dock-toggle` и `#call-pip-hide` полностью внутри окна.
  - Стили `.call-hidden-bar` вынесены из `@scope (.studio-window)`; свёрнутая панель звонка позиционируется при `top: 54px; z-index: 18` чисто под заголовком канала и полностью кликабельна.
- [x] **Kanban #4 — Тамагочи и мониторинг с RAM для всех:**
  - `GET /api/status` и `GET /api/metrics` возвращают реальную нагрузку RAM хоста/контейнера (`ram_used_mb`, `ram_total_mb`, `ram_percent`, `ram_available`) через Linux cgroup/procfs с безопасным fallback; `GET /api/metrics` остаётся admin-only.
  - Компактный Тамагочи отображается в левом rail **непосредственно над кнопкой Настроек** (которая над аватаркой текущего пользователя) + доступ в мобильной панели, для **всех** авторизованных пользователей (при включённом `builtin.tamagotchi`).
  - По клику открывается `ServerMonitorModal` со всей телеметрией + карточкой/индикатором загрузки RAM и статистикой SFU — доступно всем пользователям.

## 3. Out of Scope
- Изменение протокола шифрования текстовых сообщений или файлов (`v2`/`v3`).
- Удаление локального тестового стенда в gitignored `data/webrtc-lab/`.
- Ручная правка продакшн-файрвола на VPS (в финальном отчёте приложена точная команда для VPS: `ufw allow 50000/udp && ufw allow 50000/tcp` + синхронизация `deploy/docker-compose.yml` и `deploy/coturn/turnserver.conf` + `docker compose up -d`).

## 4. Статус шагов
- [x] Ветка `fix/v2.2.1-sfu-e2ee-and-ui-bugs` создана от `origin/main` (`b53f36f` / `v2.2.0`).
- [x] Полный аудит всех 4 Kanban-задач, SFU, TURN, Media E2EE и существующих тест-контрактов завершён.
- [x] Commit 1 (`7768423`): Go-SFU direct UDP/TCP mux, STUN public IPv4 auto-discovery, live telemetry, TURN guards, Deploy.
- [x] Commit 2 (`3bfc52a`): Media E2EE (Worker multi-key ring + missing-mimeType/DTX + `useCallManager` + WS `voice.key_request` + P2P epoch sync).
- [x] Commit 3 (`01ea1fd`): Backend RAM metrics + компактный Tamagotchi в rail над Настройками + `ServerMonitorModal` для всех пользователей.
- [x] Commit 4 (`af981ff`): Read receipts, Resizable modals + Plugins admin compact chips, Call screen share + PiP + minimized bar + регрессионный набор `v221-kanban-ui-regressions.test.tsx`.
- [x] Commit 5: Фикс re-entrant mutex deadlock в `sfu.Manager.resolveICEServers` + регрессионный тест + финализация ledger.
- [x] Полная локальная проверка (Go `16/16` `-race`, Web `50/50` Vitest `218/218` + `18/18` security-tests + `next build` + `0` high audit, Python `19/19`, Gitleaks `0 leaks`, живой 2-peer Edge E2E + визуальный аудит 7 скриншотов).
- [ ] Push ветки, единый PR, зелёные remote CI & Security checks, merge, релиз `v2.2.1`, проверка `https://hc.nexxrt.com/healthz`, закрытие 4 задач в Kanban.
