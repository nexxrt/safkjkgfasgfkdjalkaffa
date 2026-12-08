# Hybrid Plugin Template (`kind: "hybrid"`)

Гибридный плагин объединяет декларативный UI внутри HyperCord (закрепление на левой панели, окно, кнопки действий) и серверную часть (изолированное KV-хранилище, публикацию событий и опциональный HTTPS-вебхук).

## Проверка и установка
```bash
node plugins/sdk/validate-manifest.mjs plugins/templates/hybrid-template/manifest.json
```
Устанавливается администратором через окно **«Плагины» → `+` → «На сервере (для всех)»** или `POST /api/modules`.
Если требуется внешний вебхук, добавьте право `"server:webhook"` и поле `"webhook_url"` по аналогии с `../server-template/`.
