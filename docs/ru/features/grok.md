# Grok

Подключите подписку xAI Grok как провайдера моделей. Войдите через Grok CLI. Coddy читает этот вход и отправляет его на официальный прокси Grok CLI.

## Конфигурация

```yaml
providers:
  - name: grok
    type: grok
models:
  - model: grok/grok-4.7
    max_context_tokens: 256000
```

Пустой `api_base` - это `https://cli-chat-proxy.grok.com/v1`. Ключ из `api_key`, `api_key_command` или `NAME_API_KEY` строки отправляется как есть, и файл входа CLI не открывается. Без ключа Coddy читает `~/.grok/auth.json` (или путь из `CODDY_GROK_AUTH_FILE`) и отправляет этот токен только на `cli-chat-proxy.grok.com`. Для другого `api_base` нужен явный ключ. `CODDY_GROK_BASE_URL` перенаправляет все строки Grok в процессе, в том числе туда, куда может уйти токен CLI. Эта переменная нужна для тестового стенда.

Каждый запрос несёт заголовок `x-grok-client-version`. Значение берётся из `CODDY_GROK_CLIENT_VERSION` или из вывода `grok --version`. Coddy ищет `~/.grok/bin/grok`, если этот файл есть, иначе `grok` в `PATH`. `CODDY_GROK_BIN` указывает другую программу.

`user_agent` игнорируется. У этих моделей в CLI окно контекста 256000 токенов. Задайте `max_context_tokens` в строке модели, если нужен этот предел.

## Вход

Войдите через Grok CLI (`grok`). У Coddy нет собственного входа по коду устройства для этого провайдера. Когда до `expires_at` остаётся меньше 45 секунд, Coddy обновляет токен у издателя, записанного в файле входа, и записывает обратно `key`, `refresh_token` и `expires_at`. Остальные поля файла сохраняются. Grok CLI не берёт блокировку обновления Coddy, поэтому обновление может пересечься с CLI.

<!-- docsgen:source sha256=0790c2d6d98c9c71 -->
