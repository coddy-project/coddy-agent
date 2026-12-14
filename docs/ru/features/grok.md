# Grok

Провайдер `type: grok` обращается к прокси Grok CLI через OpenAI Chat Completions. Для доступа нужен ключ, который принимает этот прокси, или совместимый профиль xAI в Grok CLI.

## Конфигурация

```yaml
providers:
  - name: grok
    type: grok
models:
  - model: grok/grok-4.7
    max_context_tokens: 256000
```

По умолчанию Coddy отправляет запросы на `https://cli-chat-proxy.grok.com/v1`. Для другого `api_base` задайте ключ. Если ключ задан через `api_key`, `api_key_command` или `NAME_API_KEY`, Coddy не читает файл Grok CLI. При перенаправлении на другую схему, хост или порт Coddy прерывает запрос.

Для заголовка `x-grok-client-version` Coddy берёт значение `CODDY_GROK_CLIENT_VERSION` или запускает `grok --version`. Сначала Coddy ищет программу в `CODDY_GROK_BIN`, затем в `~/.grok/bin/grok` и `PATH`. Настройка `user_agent` не действует. Укажите модель из `grok models` и её лимит контекста вместо значений из примера.

## Вход

Выполните `grok login`, затем проверьте вход командой `grok whoami`. Сам по себе вход не гарантирует, что тариф даёт доступ к модели. Если строк `type: grok` несколько, только строка с именем `grok` может использовать профиль CLI.

В `~/.grok/auth.json` или файле из `CODDY_GROK_AUTH_FILE` должен быть ровно один подходящий профиль с `oidc_issuer` равным `https://auth.x.ai`, полями `key` и `expires_at`. Coddy не отправляет токены Cursor на сервер xAI. Нужен обычный файл до 1 МиБ, в Unix доступ к нему должен быть только у владельца.

За 45 секунд до истечения срока токена или позже Coddy при следующем запросе использует `oidc_client_id` и `refresh_token` для обновления через `https://auth.x.ai/oauth2/token`. Если этих полей нет, снова выполните `grok login`. Coddy обновляет `key`, `expires_at` и, если сервер выдал новый токен обновления, `refresh_token`. Во время обновления не меняйте профиль через Grok CLI. Блокировку учитывают только процессы Coddy.

## Grok Build через ACP

Если Grok Build использует профиль Cursor, оставьте авторизацию в CLI. В Grok Build 2.0.13 можно запустить [агента через ACP](acp-provider.md) с отдельным процессом без общего фонового сервиса:

```yaml
providers:
  - name: grok-acp
    type: acp
    acp:
      command: grok
      args: [agent, --no-leader, stdio]
      permissions: deny
models:
  - model: grok-acp/grok-4.7
```

В этом режиме инструменты запускает Grok Build, а не Coddy. `permissions: deny` отклоняет запросы разрешения, которые Grok Build передаёт в Coddy. Действия без запроса эта настройка не блокирует. Если нужен прокси, задайте `proxy` в строке провайдера рядом с `type`.

<!-- docsgen:source sha256=852a599014b72245 -->
