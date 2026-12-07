# Client Plugin Template (`kind: "client"`)

Пример клиентского плагина HyperCord, который **любой пользователь** может установить локально на своё устройство (при наличии права `can_install_client_plugins`).

## Установка
1. Проверьте манифест:
   ```bash
   node plugins/sdk/validate-manifest.mjs plugins/templates/client-template/manifest.json
   ```
2. Откройте в HyperCord окно **«Плагины»** → нажмите **`+`**.
3. Включите **«Вставить полный JSON-манифест вручную»**, вставьте содержимое `manifest.json` и нажмите **«Установить себе»**.
4. При желании закрепите плагин на левой панели кнопкой булавки.
