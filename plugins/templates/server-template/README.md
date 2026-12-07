# Server Plugin Template (`kind: "server"`)

Серверный плагин без клиентского UI. Устанавливается только администратором через `POST /api/modules` или окно «Плагины» → «На сервере».

## Настройка
1. Разверните `server.mjs` за HTTPS reverse-proxy (HyperCord блокирует незащищённый `http://` и private/loopback адреса от SSRF).
2. Замените `entrypoints.server.webhook_url` в `manifest.json` на ваш публичный `https://` URL.
3. Проверьте манифест:
   ```bash
   node plugins/sdk/validate-manifest.mjs plugins/templates/server-template/manifest.json
   ```
4. Задайте `webhook_secret` через `PUT /api/modules/community.webhook-notifier/secrets` с ключом `webhook_secret` и таким же `WEBHOOK_SECRET` в окружении `server.mjs`.
