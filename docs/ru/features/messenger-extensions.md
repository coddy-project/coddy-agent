# Расширения мессенджеров

Каналы мессенджеров в API 3 - это независимые WASM-пакеты. Coddy управляет сессиями, долгоживущими сервисами, файлами, повторами доставки, подписанными webhooks и фоновой работой. Адаптеры платформ находятся в [`messenger-extensions`](https://github.com/coddy-project/coddy-extentions/tree/main/messenger-extensions), а не в ядре Coddy.

![Жизненный цикл расширения мессенджера и доставка через общий менеджер сессий](../../assets/diagrams/extensions-v3-messenger.png)
*Расширение владеет подключением к платформе; хост владеет сессиями, ходами, лимитами доставки и постоянной очередью.*

## Независимые пакеты

| Пакет | Входящий транспорт | Исходящий транспорт |
| --- | --- | --- |
| `max` | Long polling `GET /updates` с сохранённым marker | Текст, файлы цитаты, загрузки с повтором только сообщения, edit, typing и inline-карточки |
| `yandex` | Long polling `messages/getUpdates` с сохранённым offset | `sendText` с `payload_id`, multipart `sendFile`, `getFile`, индикатор набора текста |
| `vkteams` | Long polling `events/get` с сохранённым event id | `sendText` с `request-id`, multipart `sendFile`, скачивание файлов и действия в чате |
| `viber` | Подписанный callback на `POST /coddy/channels/viber/main/webhook` | `send_message` для текста, картинок и файлов, скачивание медиа и URL через `blob.publish` |
| `express` | Подписанный callback Bot API на `POST /coddy/channels/express/main/webhook` | Прямой запрос токена BotX и `notifications/direct` |
| `express-botx` | Без polling; для прямого callback Bot API используется `express` | `/healthz` и `/api/v1/send` сервиса `lavr/express-botx` |
| `bitrix24` | `imbot.v2.Event.get` в режиме `fetch` с сохранённым offset | `Chat.Message.send` и `File.upload` |

Варианты eXpress оформлены отдельными пакетами: `express` реализует подписанный callback Bot API и прямые вызовы BotX, а `express-botx` делегирует исходящую доставку отдельному HTTP-сервису `lavr/express-botx`.

## Сборка и подключение

Склонируйте [`coddy-extentions`](https://github.com/coddy-project/coddy-extentions) рядом с `coddy-agent`, затем выполните из этого checkout:

```bash
PYTHON=python messenger-extensions/build.sh
```

Скрипт создаёт семь ZIP-файлов в `build/messenger-extensions/`. В каждом лежат собственные `manifest.json` и `backend.wasm`, поэтому платформу можно устанавливать, включать, обновлять и удалять независимо. Пакет занимает до 32 МиБ в архиве и до 64 МиБ в развёрнутом виде.

Объявите пакеты в `config.yaml`:

```yaml
extensions:
  packages:
    - path: ../build/messenger-extensions/max.zip
    - path: ../build/messenger-extensions/yandex.zip
    - path: ../build/messenger-extensions/viber.zip
    - path: ../build/messenger-extensions/bitrix24.zip
```

Пути относительные к файлу конфигурации. Пакеты включены по умолчанию; `enabled: false` устанавливает выключенный пакет. Существующий другой digest никогда не заменяется автоматически. После изменения списка перезапустите `coddy serve`. Агент может создать пакет и зарегистрировать его обычной транзакцией конфигурации, которая одобряет только точный установленный digest. Тот же список редактируется в **"Настройки → Расширения"**, рядом с каталогом установленных пакетов:

![Пути к пакетам и каталог установленных расширений в настройках](../../assets/messenger-extensions/extension-packages-dark-1280.png)
*Два настроенных пакета: Yandex включён, Viber установлен выключенным.*

Секреты хранятся в `<home>/.env`: `MAX_BOT_TOKEN`, `YANDEX_OAUTH_TOKEN`, `VK_TEAMS_TOKEN`, `VIBER_AUTH_TOKEN`, `EXPRESS_SECRET_KEY`, `EXPRESS_BOTX_API_KEY`, `BITRIX_BOT_TOKEN` и `BITRIX_WEBHOOK_TOKEN`. Манифест называет только переменную окружения; хост подставляет значение и не передаёт его гостю.

## Файлы и диалоги

Вложения и вложения цитаты проверяются по лимитам канала до чтения. Они сохраняются с уникальными именами в `.coddy/messenger/<session-id>/` рабочей папки сессии. Изображения попадают в модель как графический ввод, включая изображения из отвечаемого сообщения. Для остальных документов в промпт передаётся безопасный путь. Файлы агента собираются из изображений инструментов, сгенерированных изображений и артефактов `share_file`, после чего backend отправляет их на платформу. При ошибке загрузки пользователь видит предупреждение, а не молчание.

`workspace` и `workspaces` - необязательные обещания рабочей папки для всего канала или отдельной группы. Путь должен быть абсолютным: относительный отклоняется до создания сессии. Обещанный каталог должен существовать, а возобновлённая сессия в другом каталоге отклоняется с указанием обоих путей. Личность отправителя передаётся как недоверенный контекст хода. Разрешение или структурный вопрос можно отправить через `channel.ask`, если включены `permissions_surface` или `questions_surface`; `channel.answer` связывает ответ с нужным диалогом и пользователем и ограничивает ожидание таймаутом.

Хост делит отрендеренный UTF-16 текст, соблюдает лимиты канала и диалога, повторяет временные ошибки с тем же ключом идемпотентности и сохраняет неотправленный текст и неизменные снимки файлов в outbox. `async:true` позволяет webhook вернуть `accepted` до начала хода. `channel.stop` отменяет текущий ход, а зеркало отправляет финальный ответ из другого интерфейса один раз после короткой паузы.

## Публичные webhooks и файловые API

`webhook` объявляет общий алгоритм `hmac-sha256` или `jwt-hs256`, заголовок и секретную переменную. Хост проверяет запрос до вызова гостя. `GET /coddy/extensions/<id>/blobs/<token>` отдаёт кратковременную публичную ссылку на blob из `blob.publish`; срок действия токена ограничен, а файл остаётся доступным платформе в это время. Viber использует такие ссылки для вложений.

HTTP API расширения принимает тела до 128 МиБ, большие тела передаются дескрипторами blob. `json_body` подставляет объявленные секреты в JSON-шаблон. `json_blob` вставляет blob в одну отмеченную `${BLOB_BASE64}` строку без размещения файла в памяти гостя. `crypto.hmac` подписывает данные объявленным секретом, не раскрывая его.

## Запуск в фоне

Все каналы работают в существующем supervisor:

```bash
coddy serve --daemon
coddy serve status
coddy serve restart
coddy serve stop
```

В Linux `coddy serve install` устанавливает и запускает пользовательский сервис systemd. В Windows команда регистрирует собственную службу Windows. Ошибка backend приводит к перезапуску внутри worker через пять секунд, а упавший worker заменяется диспетчером. См. [Запуск Coddy как демона](../operate/serve.md).

## Как реализовать другой мессенджер

Используйте `sdk/messenger`. Реализуйте `Serve` и `Send`; добавьте `SendFile`, `Webhook`, `Health`, `Edit`, `Typing`, `Ask` или `Measure` только если платформа их поддерживает. В SDK нет эндпоинтов платформ. Новый адаптер не требует изменений ядра: поместите его рядом с манифестом v3 и соберите той же командой, что и примеры. Контракты и тесты в сопутствующем репозитории [`messenger-extensions`](https://github.com/coddy-project/coddy-extentions/tree/main/messenger-extensions) показывают polling, подписанные callbacks, обновление токена, multipart-загрузку, JSON-бlobs, идемпотентность и скачивание файлов.

<!-- docsgen:source sha256=a7b94e4dfc70a95b -->
