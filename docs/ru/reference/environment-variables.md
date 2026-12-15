# Переменные окружения

Здесь собраны все переменные, которые читает бинарник `coddy`, сгруппированные по областям, с указанием файла, который их читает, и страницы, где описана связанная с ними функция. Приоритет везде одинаков - флаг командной строки перекрывает окружение, а окружение перекрывает `config.yaml` и встроенное значение по умолчанию. Прежде чем Coddy обращается к переменным ниже, окружение пополняют два механизма. `$CODDY_HOME/.env` читается при запуске (`internal/config/dotenv.go`) и задаёт только те переменные, которые ещё не заданы, поэтому оболочка, Docker или systemd всегда важнее файла. Ссылки `${VAR}` внутри `config.yaml` раскрываются из окружения процесса при загрузке файла (`internal/config/expand.go`); `$$` обозначает буквальный знак доллара, а `${CWD}` - заполнитель сессии, который из окружения не берётся. Переменные, которые существуют только для набора тестов, харнесов из примеров и CI, перечислены в конце и в сам продукт не входят.

## Пути и конфигурация

| Переменная | Кто читает | Значение | Где описано |
|---|---|---|---|
| `CODDY_HOME` | `internal/config/paths.go` | Каталог состояния, в нём `config.yaml`, `sessions/`, `skills/`, учётные данные провайдеров в `providers/`, расписки о доверии и `.env`. По умолчанию `~/.coddy`; флаг `--home` перекрывает переменную. | [Конфигурация](../getting-started/configuration.md#расположение-файла-конфигурации-и-пути) |
| `CODDY_CWD` | `internal/config/paths.go` | Рабочий каталог сессии, клиент которой его не передаёт; при запуске приводится к абсолютному пути. По умолчанию рабочий каталог процесса; флаг `--cwd` перекрывает переменную. | [Конфигурация](../getting-started/configuration.md#расположение-файла-конфигурации-и-пути) |
| `CODDY_COMPUTER_USE` | `internal/tools/export.go` | Значение `native` включает управление через Win32 без Python. Любое другое непустое значение отключает оба драйвера. | [Управление компьютером](../features/tool-scripts.md#управление-компьютером) |
| `CODDY_COMPUTER_USE_PYTHON` | `internal/tools/export.go` | Абсолютный путь к доверенному интерпретатору Python 3 с PyAutoGUI и Pillow. Включает управление рабочим столом. По умолчанию выключено. | [Управление компьютером](../features/tool-scripts.md#управление-компьютером) |
| `CODDY_CONFIG` | `internal/config/paths.go` | Файл конфигурации, который нужно загрузить. По умолчанию `$CODDY_HOME/config.yaml`; флаг `--config` перекрывает переменную. | [Конфигурация](../getting-started/configuration.md#расположение-файла-конфигурации-и-пути) |

`${CODDY_HOME}` внутри `config.yaml` при чтении файла заменяется на итоговый каталог состояния (`internal/config/expand.go`), что бы ни содержала сама переменная.

## Провайдеры и ключи

Ключ провайдера берётся по порядку из литерала `api_key`, из stdout команды `api_key_command`, затем из переменной `NAME_API_KEY`, где `NAME` - имя провайдера в верхнем регистре с дефисами, заменёнными на подчёркивания (`rpa` превращается в `RPA_API_KEY`, `my-lab` - в `MY_LAB_API_KEY`). Имя строит `config.ProviderAPIKeyEnvVarName` в `internal/config/providers.go`, и все интерфейсы, которые сообщают, откуда взяты учётные данные (`coddy providers list`, вход в NeuralDeep по HTTP, кеш расхода лимитов), вызывают эту же функцию. Строка `codex` ключ не ищет - она входит через ChatGPT, не читает ни один из трёх источников и не запускает `api_key_command`.

| Переменная | Кто читает | Значение | Где описано |
|---|---|---|---|
| `NAME_CURSOR_ADMIN_API_KEY` | `external/httpserver/cursor_usage_http.go` | Необязательный ключ Cursor Team Admin API для сохранённой строки провайдера `NAME`. По запросу из настроек сервер получает расходы участника, вошедшего через CLI, с сохранёнными настройками прокси. Ключ не связан со входом CLI или личными лимитами. Имя `NAME` преобразуется как для `NAME_API_KEY`; если имена двух строк дают одно имя переменной, сервер отклоняет запрос. | [HTTP API](http-api.md) |
| `NAME_API_KEY` | `internal/config/providers.go` (`EffectiveAPIKey`) | Запасной ключ провайдера `name`, если `api_key` и `api_key_command` ничего не дали. Читается при сборке запроса, а не при загрузке файла. Проверка безопасности команд читает переменную своей строки neuraldeep, а без такой строки `NEURALDEEP_API_KEY`. | [Конфигурация](../getting-started/configuration.md#полная-схема-конфигурации), [Безопасность команд](../features/decisions.md#учётные-данные) |
| `OPENAI_API_KEY` | `internal/config/config.go` | Кроме правила `NAME_API_KEY` для провайдера с именем `openai`, работает и так - если в файле совсем нет ни `providers`, ни `models`, загрузчик сам создаёт из этого ключа провайдер `openai` с моделью `openai/gpt-5.4`. | [Конфигурация](../getting-started/configuration.md#полная-схема-конфигурации), [Docker](../getting-started/docker.md#docker-compose) |
| `ANTHROPIC_API_KEY` | `internal/config/config.go` | Такая же начальная настройка для провайдера `anthropic` с моделью `anthropic/claude-sonnet-4-6`; применяется, когда `OPENAI_API_KEY` пуст. | [Конфигурация](../getting-started/configuration.md#полная-схема-конфигурации) |
| `BRAVE_API_KEY` | `internal/config/tools.go` (`ToolSettings`) | Ключ Brave Search API, если `tools.websearch.brave_api_key` пуст; с ключом движок `brave` обращается к официальному API вместо публичной страницы результатов. Читается, когда ход собирает настройки инструментов, поэтому в `config.yaml` ничего записывать не нужно. | [Веб-поиск](../features/web-search.md#ключ-brave-search-api) |
| `DEEPSEEK_API_KEY` | `internal/config/tools.go` (`ToolSettings`) | Ключ DeepSeek Search API, если `tools.websearch.deepseek_api_key` пуст. У движка `deepseek` нет публичной страницы для парсинга, поэтому без ключа он недоступен. Читается, когда ход собирает настройки инструментов, поэтому в `config.yaml` ничего записывать не нужно. | [Веб-поиск](../features/web-search.md#поисковики) |
| `TELEGRAM_BOT_TOKEN` | `internal/config/gateway.go` (`EffectiveToken`) | Токен бота, если `gateways.telegram.token` пуст. | [Telegram-шлюз](../surfaces/gateway.md#быстрый-старт-telegram) |
| `PACHCA_BOT_TOKEN` | `internal/config/gateway.go` (`PachcaGatewayConfig.EffectiveToken`) | Токен бота Pachca, если `gateways.pachca.token` пуст. | [Шлюз Pachca](../surfaces/pachca.md#конфигурация) |
| `KIMI_CODE_HOME` | `internal/llm/kimi_cli_auth.go` | Каталог состояния Kimi CLI как резервный источник учётных данных для подходящей строки подписки. По умолчанию `~/.kimi-code`; Coddy читает токен доступа без изменений. | [Kimi](../features/kimi.md#вход-и-резервный-источник-kimi-cli) |
| `CODEX_HOME` | `internal/llm/codex_auth.go` | Каталог состояния Codex CLI, к `auth.json` которого обращается провайдер `type: codex`, если собственного входа Coddy нет. По умолчанию `~/.codex`. | [Конфигурация](../getting-started/configuration.md#расположение-файла-конфигурации-и-пути) |
| `CODDY_CODEX_BASE_URL` | `internal/llm/codex_auth.go` | Переопределяет эндпоинт бэкенда Codex для всего процесса; `api_base` для `type: codex` намеренно игнорируется, чтобы файл конфигурации никогда не смог перенаправить OAuth-токен. Чтение расхода лимитов аккаунта берёт хост из этого же эндпоинта. | [Конфигурация](../getting-started/configuration.md#расположение-файла-конфигурации-и-пути) |
| `CODDY_CODEX_CACHE_DIAGNOSTICS` | `internal/llm/codex_cache_diagnostics.go` | `1` включает диагностику запросов Codex и сворачивания результатов при `agent.codex_cache=debug`. По умолчанию выключена. | [Диагностика кеша Codex](#диагностика-кеша-codex) |
| `CODDY_NEURALDEEP_HUB_URL` | `internal/llm/neuraldeep_auth.go` | Хаб, который выдаёт ключи при `coddy providers login neuraldeep` и отдаёт данные панели лимитов; перекрывает развёртывание, выбранное по `api_base`. | [Конфигурация](../getting-started/configuration.md) |
| `CODDY_NEURALDEEP_BASE_URL` | `internal/llm/neuraldeep_auth.go` | Базовый адрес API, куда идут все запросы NeuralDeep; перекрывает `api_base`. Предназначен для стендов и тестов. | [Консоль](../surfaces/console.md#тестирование) |
| `CODDY_OPENCODE_BASE_URL` | `internal/llm/opencode.go` | Базовый адрес запросов генерации и каталога OpenCode; перекрывает `api_base` (Go или Console). Предназначен для стендов и тестов. | [OpenCode](../features/opencode.md#два-шлюза) |
| `CODDY_OPENCODE_CONSOLE_URL` | `internal/llm/opencode_oauth.go` | Базовый адрес Console для входа по коду устройства, получения данных аккаунта и обновления токенов. По умолчанию `https://opencode.ai/console`. Предназначен для стендов и тестов; не зависит от адреса генерации. | [OpenCode](../features/opencode.md#вход-в-аккаунт) |
| `CODDY_DEVIN_API_SERVER_URL` | `internal/llm/devin_auth.go` | Сервер Devin API, куда идут все запросы `type: devin` (пользовательский JWT, каталог моделей, чат, чтение расхода лимитов аккаунта), а также запасной адрес для обмена кода входа; действует на весь процесс. `api_base` для `type: devin` игнорируется, поэтому файл конфигурации не может перенаправить токен сессии. Предназначен для стендов и тестов. | [Devin](../features/devin.md#стенды-и-тесты) |
| `CODDY_DEVIN_WEBAPP_URL`, `CODDY_DEVIN_API_URL` | `internal/llm/devin_auth.go` | Хост страницы входа (`https://app.devin.ai`) и Devin API, который при `coddy providers login devin` обменивает код входа на токен сессии (`https://api.devin.ai`). Предназначены для стендов и тестов. | [Devin](../features/devin.md#стенды-и-тесты) |
| `CODDY_ACP_DEPTH` | `internal/llm/acp_pool.go` | Coddy задаёт её в окружении агента, которого запускает провайдер `type: acp`. Значение на единицу больше, чем у самого Coddy (если у него переменной нет, его значение считается равным 0). Coddy, запущенный так (`coddy acp` как агент строки `acp`), при значении 3 не запускает своего агента, и цепочка агентов, запускающих друг друга, обрывается. Вручную её не задают. | [ACP-агент как модель](../features/acp-provider.md#процесс-агента) |
| `CODDY_DEVIN_CLI_CREDENTIALS` | `internal/llm/devin_auth.go` | Файл `credentials.toml` Devin CLI, к которому обращается провайдер `type: devin`, если собственного входа Coddy нет. По умолчанию `$XDG_DATA_HOME/devin/credentials.toml` или `~/.local/share/devin/credentials.toml`, смотря какой из них существует. | [Devin](../features/devin.md#откуда-берётся-токен-сессии) |
| `CODDY_GROK_AUTH_FILE` | `internal/llm/grok.go` | Файл `auth.json` Grok CLI. Coddy читает его, только если строка `type: grok` может использовать вход через CLI, работает с эндпоинтом по умолчанию и не имеет ключа. По умолчанию `~/.grok/auth.json`. | [Grok](../features/grok.md#конфигурация) |
| `CODDY_GROK_BIN` | `internal/llm/grok.go` | Программа, чей `--version` задаёт `x-grok-client-version`, если `CODDY_GROK_CLIENT_VERSION` пуст. По умолчанию `~/.grok/bin/grok`, когда этот файл есть, иначе `grok` в `PATH`. | [Grok](../features/grok.md#конфигурация) |
| `CODDY_GROK_CLIENT_VERSION` | `internal/llm/grok.go` | Значение заголовка `x-grok-client-version`. Если пусто, Coddy запускает `grok --version`. | [Grok](../features/grok.md#конфигурация) |
| `SSH_AUTH_SOCK` | `internal/tools/ssh/agent.go` | Сокет SSH-агента, который `ssh_run_command` пробует раньше файлов ключей; если переменная не задана или сокет недоступен, используются только файлы ключей. | [Конфигурация](../getting-started/configuration.md#удалённое-выполнение-по-ssh) |
| `BROWSER`, `NO_BROWSER` | `internal/platform/browser.go` | Может ли `coddy providers login` открыть браузер и чем. `BROWSER` называет программу, которая откроет страницу (`none` отключает открытие; шаблон с `%` или список через `:` игнорируются, и вместо них перебираются программы из `PATH`); заданная `NO_BROWSER` тоже отключает открытие. В Linux должна быть задана `DISPLAY` или `WAYLAND_DISPLAY`, а SSH-сессия (задана `SSH_CONNECTION`, `SSH_TTY` или `SSH_CLIENT`) на любой платформе считается сессией без браузера. | [Безопасность и доверие](../operate/security.md#секреты) |
| `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` | `internal/netx/dial.go` (`http.ProxyFromEnvironment` из Go) | Прокси для HTTP-транспортов, которые строит `internal/netx`, если раздел, который они обслуживают, не задаёт свой `proxy`; явный `proxy` их заменяет. Их учитывают и `http_request` с `webfetch`, если вызов не передаёт свой `proxy` (или `direct`), и все запросы строки LLM-провайдера и Telegram-бота, если `providers[].proxy` или `gateways.telegram.proxy` не равен `none` и не содержит URL прокси. Читаются и написания в нижнем регистре (`http_proxy`, `https_proxy`, `no_proxy`); если заданы оба написания одной переменной, побеждает верхний регистр, причём для туннеля роя, который устанавливает `internal/netx`, так же, как для запросов рядом с ним. `ALL_PROXY` не читается. | [Рой](../operate/swarm.md#шифрование-и-прокси), [Прокси провайдера](../getting-started/configuration.md#прокси-провайдера), [Telegram-шлюз](../surfaces/gateway.md#прокси) |

### Диагностика кеша Codex

Чтобы ненадолго включить запись диагностики, задайте `CODDY_CODEX_CACHE_DIAGNOSTICS=1` в окружении
процесса Coddy или в `$CODDY_HOME/.env`. Добавьте запись в `logger.levels` в файле `config.yaml`.

```yaml
logger:
  levels:
    - component: agent.codex_cache
      level: debug
```

Остальные настройки журнала не меняйте. Если Coddy работает как сервис, [перезапустите его](../operate/serve.md#подхват-изменений-конфигурации),
чтобы процесс прочитал окружение. Когда закончите сбор записей, уберите переменную из окружения или
удалите строку из `.env`, затем перезапустите Coddy.

В пределах одного процесса сопоставляйте записи `codex cache projection`, `codex cache wire` и
`codex cache usage` по `call_id`. Первая показывает число заменённых результатов. Вторая сравнивает
сериализованный запрос с тем, который Coddy отправил раньше. Третья показывает число входных,
кешированных входных и выходных токенов по данным провайдера. Ноль в счётчике кешированных токенов
может означать, что провайдер не сообщил это число.

Coddy отводит `comparison_scope: turn` для первого основного вызова, который отслеживает
в пользовательском ходе или при автоматическом продолжении после завершения фоновой задачи.
В таких записях `codex cache wire` поле `turn_kind` содержит `user` или `background_wake`.
Если запросы двух ходов можно сравнить, `previous_turn_kind` показывает тип предыдущего хода.

Coddy берёт предыдущий ход одного из этих типов в той же сессии. Для сравнения он сохраняет хеши
последнего подходящего шага этого хода. Шаг подходит, если вызов завершился успешно, не был попыткой
восстановления, а Coddy смог проверить содержимое единственной отправки и подтвердить маршрут.
Если более поздний шаг на этом маршруте не подходит, база сравнения может сохраниться. Coddy
сравнивает запросы только при совпадении маршрутов и не берёт запрос из более раннего хода.
Для следующих запросов того же хода `comparison_scope` равно `step` и указывает на предыдущий
шаг, в том числе когда Coddy отвечает на сообщения `steer` из очереди. Когда Coddy берёт
пользовательский запрос `after_turn` из очереди на границе ходов, начинается новое сравнение.
Это относится и к `/goal` от пользователя, если команда запускает модель. Запуск или возобновление
цели через `session_goal` по запросу модели считается вспомогательным, даже после прерывания.
Его шаги могут попасть в журнал, но не используют и не заменяют базу для сравнения между ходами.
Та же база не меняется при других вспомогательных запросах, промптах от расширений, ходах
субагентов и продолжении цикла после ответа на запрос разрешения.

![Как Coddy выбирает запрос для сравнения между ходами в записи codex cache wire](../../assets/diagrams/codex-cache-baseline.png)

Если сравнение удалось, `previous_call_id` указывает на вызов, с которым сравнили запрос,
а `elapsed_ms` показывает время между отправками запросов. `common_items` показывает, сколько первых
элементов массива `input` совпадают целиком в сериализованном виде. `first_diff` показывает индекс
первого отличия, считая с нуля, или `-1`, если массивы совпали. Эти поля описывают отправленный запрос.
Число кешированных токенов показывает только запись `codex cache usage`.

- `instructions_changed` относится только к полю верхнего уровня `instructions`;
- `dynamic_instructions_changed` показывает изменение этого поля, если оба вызова используют
  [динамические инструкции Responses](config.md#инструкции-responses-и-повторная-передача-рассуждения);
- `stable_prefix_changed` отмечает правку или сокращение прежнего `input`, а также изменение
  параметров запроса, инструментов или способа передачи инструкций. Если динамические инструкции
  отключены, флаг также отмечает изменение поля верхнего уровня `instructions`. Добавление элементов в конец `input` или правка только
  динамических инструкций сами по себе не приводят к `stable_prefix_changed: true`;
- `instruction_routing_changed` показывает переход на динамические инструкции или обратно;
- `leading_instructions_changed` показывает, появилось ли, исчезло или изменилось сообщение с ролью
  `developer` или `system` в `input[0]`;
- `tools_changed` относится к полю верхнего уровня `tools`, `options_changed` - ко всем полям
  верхнего уровня, кроме `input`, `instructions` и `tools`, а `field_layout_changed` - к именам
  и порядку полей верхнего уровня.

В записи `codex cache wire` поле `runtime_mode` показывает, как запрос передал состояние
рантайма, а `runtime_fallback_reason` объясняет, почему Coddy выбрал запасной режим.
Счётчики `replay_envelopes_sent`, `replay_items_sent` и `replay_reasoning_items_sent` показывают,
сколько конвертов, исходных элементов ответа и элементов рассуждения из этих конвертов Coddy
подтвердил в исходящем запросе. `reasoning_items_sent` учитывает и элементы рассуждения,
отправленные без конверта. `local_rejections` показывает, сколько конвертов или записей
рассуждения старого формата Coddy не использовал и по каким причинам.
Отдельная запись `codex cache replay capture` объясняет, почему готовый ответ не получил конверт.
Запись `codex cache replay storage` показывает, подтвердил ли Coddy запись конверта на диск,
оставил его в текущей истории без подтверждения записи или отбросил. Подтверждение записи не
означает, что Coddy отправил конверт в одном из последующих запросов.

Если бэкенд сообщает `input_transformations`, запись `codex cache input transformations` показывает их число.
`reasoning_prefix_mismatch_removed` показывает, сколько элементов рассуждения бэкенд удалил из-за несовпадения префикса.
Если список преобразований не пуст, Coddy не создаёт конверт для повторной передачи. Это правило действует и при динамических инструкциях.
В журнал не попадают идентификаторы элементов, текст промпта и зашифрованное рассуждение.

Если сравнение невозможно, запись содержит `baseline_reason`. Примеры значений:

- `no_retained_baseline` для новой или заново открытой сессии, после отключения диагностики или
  вытеснения базы сравнения;
- `external_history_change`, если историю сессии изменил другой процесс Coddy;
- `scope_changed`, `route_switched` или `route_not_observed`, если условия сравнения или маршруты
  не совпали либо диагностика не отслеживает этот маршрут;
- `recovery`, `call_failed`, `retry_send`, `retried_send` или `turn_cancelled`, если нет подходящей
  отправки для сравнения;
- `body_limit`, `item_limit`, `redirected` или `route_unconfirmed`, если Coddy не может проверить
  тело запроса в пределах лимитов или подтвердить прямую доставку.

Coddy хранит базы сравнения только в памяти процесса, не более чем для 32 сессий. Чтобы освободить
место, Coddy вытесняет записи неактивных сессий. В диагностических записях нет исходного содержимого
запросов и ответов, хешей, учётных данных, идентификаторов сессий и провайдера. Передавайте только эти
диагностические записи. Другие записи журнала могут содержать сообщения об ошибках в том виде,
в каком их вернул провайдер. Диагностика увеличивает нагрузку при обработке больших запросов.
При каждой отправке диагностика анализирует не более 8 МиБ тела запроса и 8192 элементов `input`.
При обычной работе оставляйте её выключенной.

## Удалённый режим, HTTP и рой

| Переменная | Кто читает | Значение | Где описано |
|---|---|---|---|
| `CODDY_HTTP_TOKEN` | `cmd/coddy/serve.go` | Bearer-токен, который `coddy serve` требует на `/v1/*` и `/coddy/*`, если не задан `--auth-token`; `httpserver.auth_token` идёт после обоих. Токен из флага или окружения переживает горячую перезагрузку и в файл не записывается. | [Удалённый режим](../operate/remote.md#токен), [HTTP API](http-api.md#аутентификация-необязательно) |
| `CODDY_HTTP_USER` | `external/httpserver/serve.go` | Имя учётной записи для формы входа веб-интерфейса. Вместе с `CODDY_HTTP_PASSWORD` она сама включает форму, так же как `CODDY_HTTP_TOKEN` включает проверку bearer-токена, и перекрывает `httpserver.login.user` из файла. Явный `httpserver.login.enable: false` всё равно выключает форму. | [Удалённый режим](../operate/remote.md#форма-входа), [HTTP API](http-api.md#вход-в-веб-интерфейс-необязательно) |
| `CODDY_HTTP_PASSWORD` | `external/httpserver/serve.go` | Пароль к `CODDY_HTTP_USER` открытым текстом. Сервер хеширует его argon2id при запуске и никогда не записывает в `config.yaml`, поэтому естественное место для него - `$CODDY_HOME/.env`. Флага для него нет, потому что пароль в командной строке виден в `ps`. | [Удалённый режим](../operate/remote.md#форма-входа), [HTTP API](http-api.md#вход-в-веб-интерфейс-необязательно) |
| `CODDY_REMOTE_TOKEN` | `internal/remote/resolve.go` | Токен, который консоль и `coddy acp` отправляют с `--remote`, если его не дают ни `--remote-token`, ни `token` подходящей записи `httpserver.remotes`. | [Удалённый режим](../operate/remote.md#токен) |
| `CODDY_SWARM_TOKEN` | `external/swarm/serve.go`, читается в `cmd/coddy/serve.go` | Bearer-токен, который клиенты предъявляют релею, если не задан `--swarm-auth-token`; `swarm.auth_token` идёт после обоих. | [Рой](../operate/swarm.md#безопасность), [Справочник config.yaml](config.md#связанные-переменные-окружения) |
| `CODDY_SWARM_PAIRING_TOKEN` | `external/swarm/serve.go`, читается в `cmd/coddy/serve.go` | Секрет, который узел предъявляет при регистрации, если не задан `--swarm-pairing-token`; при каждой перезагрузке добавляется к `swarm.pairing_tokens`. | [Рой](../operate/swarm.md#безопасность), [Справочник config.yaml](config.md#связанные-переменные-окружения) |
| `CODDY_PACHCA_API_BASE` | `internal/config/gateway.go`, читается в `external/gateway/pachca/bot.go` и `internal/dryrun/network.go` | Базовый адрес API, к которому шлюз Pachca и проверка `--dry-run` обращаются вместо `https://api.pachca.com/api/shared/v1`, например тестовый сервер или стенд на этой машине. | [Шлюз Pachca](../surfaces/pachca.md#запуск) |
| `CODDY_TELEGRAM_API_BASE` | `internal/config/gateway.go`, читается в `external/gateway/telegram/bot.go` и `internal/dryrun/network.go` | Адрес Bot API, к которому Telegram-шлюз и проверка `--dry-run` обращаются вместо `https://api.telegram.org`, например собственный сервер Bot API или офлайн-стенд [tgfake](../contributing/tgfake.md). | [Telegram-шлюз](../surfaces/gateway.md#отладка-на-поддельном-bot-api), [Конфигурация](../getting-started/configuration.md#пробный-запуск---проверка-того-на-что-указывает-файл) |
| `CODDY_SERVE_ROLE` | `internal/serve/daemon.go` | `coddy serve --daemon` задаёт её процессам, которые запускает заново, со значением `dispatcher` или `worker`, чтобы каждая из двух половин знала свою роль. Значение `service` сообщает `coddy serve` на переднем плане, что его снова запустит менеджер сервисов, поэтому изменение конфигурации, которое меняет адрес прослушивания, завершает процесс с кодом 75, а не ждёт ручного перезапуска; его задаёт systemd-юнит из `coddy serve install`, может задать и ваш собственный супервизор. Не задавайте `dispatcher` или `worker` вручную. | [Самоперезапуск](../operate/serve.md#самоперезапуск) |
| `CODDY_UI_THEME`, `CODDY_UI_WALLPAPER` | `internal/config/ui_defaults.go`, отдаётся в `GET /coddy/info` | Дефолты веб-интерфейса для всех браузеров: `CODDY_UI_THEME` задаёт тему, с которой открывается браузер без cookie `coddy_ui_theme`, `CODDY_UI_WALLPAPER` - файл из галереи обоев сервера, который показывается, пока пользователь не выбрал свой фон. Собственный выбор пользователя всегда важнее. | [Веб-интерфейс](../surfaces/web-ui.md) |

## Обновления

| Переменная | Кто читает | Значение | Где описано |
|---|---|---|---|
| `CODDY_UPDATE_NOTES` | `internal/update/notes.go` | `0`, `false`, `no` или `off` запрещают `coddy update` выводить релизы между старой и новой версией; действует так же, как `--no-notes`. | [Обновление](../getting-started/update.md#что-изменилось) |

## Переменные, передаваемые хукам

Процесс хука наследует всё окружение Coddy и дополнительно получает переменные ниже (`internal/hooks/runner.go`).

| Переменная | Кто читает | Значение | Где описано |
|---|---|---|---|
| `CODDY_PROJECT_DIR`, `CLAUDE_PROJECT_DIR` | процесс хука | Рабочий каталог сессии, под обоими именами, чтобы хук Claude Code работал без изменений. | [Хуки](../features/hooks.md#что-получает-хук) |
| `CODDY_SESSION_ID` | хуки и `run_command` | ID сессии, которая запустила хук или команду. | [Хуки](../features/hooks.md#что-получает-хук) |
| `CODDY_HOOK_EVENT` | процесс хука | Имя события, например `PreToolUse`. | [Хуки](../features/hooks.md#что-получает-хук) |
| `CODDY_HOME` | процесс хука | Итоговый каталог состояния, если он известен. | [Хуки](../features/hooks.md#что-получает-хук) |

MCP-серверы, запущенные через stdio, получают окружение Coddy плюс словарь `env` из своего описания (`internal/mcp/client.go`); его значения проходят то же раскрытие `${VAR}`, что и остальная конфигурация.

## Консоль и терминал

| Переменная | Кто читает | Значение | Где описано |
|---|---|---|---|
| `CODDY_LANG` | `internal/docs/lang.go` (`LangFromEnv`) | Язык документации, которую читают справка по F1 в консоли, `coddy docs` и ходы консоли (`ru` или `en`, любое написание локали); читается раньше переменных локали ниже. Так язык выбирают в системе, где ни одна из них не задана, в том числе в Windows. `coddy docs --lang` важнее. | [Встроенная документация](../features/built-in-docs.md#языки) |
| `LC_ALL`, `LC_MESSAGES`, `LANG` | `internal/docs/lang.go` (`LangFromEnv`) | Локаль терминала, читается в этом порядке, если `CODDY_LANG` не задана: первая заданная выбирает язык документации (`ru_RU.UTF-8` - русский; `C`, язык без перевода или ничего - английский). | [Встроенная документация](../features/built-in-docs.md#языки) |
| `COLORFGBG` | `external/cli/run.go` | При `--theme auto` фон `7` или `15` выбирает светлую тему, любое другое значение - тёмную. | [Консоль](../surfaces/console.md#флаги) |
| `COLORTERM` | `external/cli/theme.go` | `truecolor` или `24bit` переключают палитру консоли на 24-битный цвет. | [Консоль](../surfaces/console.md) |
| `SSH_CONNECTION`, `SSH_TTY` | `external/cli/tui/terminal.go` | Одиночное нажатие Escape распознаётся через 100 мс по SSH и через 10 мс локально. | [Клавиатура](keyboard.md) |
| `COLUMNS` | `internal/skills/commands.go` | Ширина таблицы `coddy skills list`; по умолчанию 100, значения меньше 40 игнорируются. | [Скилы](../features/skills.md) |

## Android (Termux)

Их читает только сборка для Android (`internal/platform/android.go`, `android_init.go`), где их экспортирует Termux. Ни одну из них не нужно задавать вручную.

| Переменная | Кто читает | Значение | Где описано |
|---|---|---|---|
| `TERMUX__PREFIX`, `PREFIX` | `internal/platform/android.go` | Префикс Termux, взятый из первой из двух переменных, где записан абсолютный путь; по умолчанию `/data/data/com.termux/files/usr`. Coddy берёт из него `etc/tls/cert.pem` и `tmp`, а для пути `/bin/...` или `/usr/bin/...` - программы из его `bin`. | [Android (Termux)](../getting-started/android.md#что-coddy-подстраивает-на-android) |
| `TERMUX_APP__DATA_DIR`, `TERMUX_APP__LEGACY_DATA_DIR` | `internal/platform/android.go` | Каталог данных приложения под обоими его именами. Программа внутри него запускается через `/system/bin/linker64`, если так был запущен сам Coddy; без этих переменных его заменяет каталог, в котором лежит префикс. | [Android (Termux)](../getting-started/android.md#что-coddy-подстраивает-на-android) |
| `SSL_CERT_FILE` | `crypto/x509` из Go | Если переменная не задана, а файл существует, ей присваивается `$PREFIX/etc/tls/cert.pem`, чтобы корневые сертификаты Termux считались доверенными наравне с хранилищем Android. | [Android (Termux)](../getting-started/android.md#что-coddy-подстраивает-на-android) |
| `TMPDIR` | `os.TempDir` из Go | Если переменная не задана, ей присваивается `$PREFIX/tmp`, потому что значение Go по умолчанию для Android, `/data/local/tmp`, недоступно приложению для записи. | [Android (Termux)](../getting-started/android.md#что-coddy-подстраивает-на-android) |
| `TERMUX_EXEC__PROC_SELF_EXE` | дочерний процесс | Задаётся программе, которую Coddy запускает через системный компоновщик, и содержит путь к этой программе, потому что `/proc/self/exe` в этом случае указывает не на неё; у всех остальных дочерних процессов удаляется. | [Android (Termux)](../getting-started/android.md#что-coddy-подстраивает-на-android) |

## Docker и compose

Эти переменные читают compose-файлы и `Dockerfile`, а не бинарник. Внутри контейнера образ задаёт `CODDY_HOME=/home/user/.coddy`, `CODDY_CWD=/workspace` и `CODDY_CONFIG=/home/user/.coddy.yaml`, а оба compose-файла переопределяют `CODDY_CONFIG` смонтированным `/home/user/.coddy/config.yaml`.

| Переменная | Кто читает | Значение | Где описано |
|---|---|---|---|
| `CODDY_IMAGE` | `docker-compose.yml` | Образ для запуска; по умолчанию `ghcr.io/coddy-project/coddy-agent:latest`. | [Docker](../getting-started/docker.md#docker-compose) |
| `CODDY_COMMAND` | `docker-compose.yml`, `docker-compose.dev.yml` | Командная строка контейнера; по умолчанию `serve -H 0.0.0.0 -P 12345`. | [Docker](../getting-started/docker.md#docker-compose) |
| `CODDY_HTTP_BIND` | оба compose-файла | Адрес хоста, на котором публикуется порт; по умолчанию `127.0.0.1`, `0.0.0.0` открывает его в сеть. | [Docker](../getting-started/docker.md#docker-compose) |
| `CODDY_HTTP_PORT` | оба compose-файла | Порт хоста, который пробрасывается на порт 12345 контейнера. | [Docker](../getting-started/docker.md#docker-compose) |
| `CODDY_CONFIG`, `CODDY_CWD`, `CODDY_HOME` | оба compose-файла | Пути на хосте, которые монтируются как файл конфигурации, рабочая папка и каталог состояния (по умолчанию `./config.yaml`, `./workspace`, `./coddy_home`). | [Docker](../getting-started/docker.md#docker-compose) |
| `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `DEEPSEEK_API_KEY`, `TELEGRAM_BOT_TOKEN` | оба compose-файла | Передаются с хоста в контейнер; пустые, если не заданы. | [Docker](../getting-started/docker.md#docker-compose) |
| `CODDY_VERSION`, `CODDY_BUILD_TAGS` | `docker-compose.dev.yml` | Тег и список тегов сборки через запятую для локально собранного образа. | [Docker](../getting-started/docker.md#docker-compose) |

## Разработка, тесты и CI

Ни одну из этих переменных не читает релизный бинарник. Они нужны участникам разработки и перечислены здесь, чтобы поиск grep по дереву не находил недокументированных имён.

| Переменная | Кто читает | Значение | Где описано |
|---|---|---|---|
| `CODDY_HOOK_LINT`, `CODDY_HOOK_FORMAT`, `CODDY_HOOK_DOCS`, `CODDY_HOOK_TESTS`, `CODDY_HOOK_SKIP` | `scripts/checks.sh`, который запускает `.githooks/pre-commit` | Проверка перед коммитом. `CODDY_HOOK_LINT=0` пропускает линтер, `CODDY_HOOK_FORMAT=0` - проверку SPA через Prettier (она запускается, когда в коммит добавлены файлы SPA), `CODDY_HOOK_DOCS=0` - проверку документации, `CODDY_HOOK_TESTS=fast|full|matrix` добавляет тесты, `CODDY_HOOK_SKIP=1` обходит проверку целиком. | [Заметки для агентов](../../../AGENTS.md) |
| `CODDY_UI_BACKEND` | `external/ui/vite.config.ts` | Адрес `coddy serve`, на который dev-сервер Vite проксирует `/v1`, `/coddy`, `/swarm`, `/docs` и `/openapi.*` во время работы над SPA. | [Указатель ассетов](../../assets/INDEX.md) |
| `CODDY_LIVE_MODEL`, `NEURALDEEP_API_KEY` | `internal/agent/live_neuraldeep_test.go` | Включают живую проверку против эндпоинта NeuralDeep; без обеих переменных тест пропускается. | заголовок файла |
| `NEURALDEEP_API_KEY` | `internal/llm/decisions_live_test.go`, `internal/agent/decisions_live_e2e_test.go` | Включает живые пробы против реального decisions-эндпоинта, транспортную и сквозную через полный ход; обе пропускаются без ключа. | [Безопасность команд](../features/decisions.md#тестирование) |
| `CODDY_BIN`, `CODDY_CONFIG`, `CODDY_HOME`, `CODDY_CWD`, `SESSION_ROOT`, `SESSION_ID`, `BASE_URL`, `MODEL`, `WORK_DIR`, `CODDY_CHAT_PROFILE`, `NEURALDEEP_API_KEY`, `RPA_API_KEY` | скрипты-харнесы в `examples/` | Какой бинарник, конфигурацию, сервер и модель использует сквозной скрипт; docstring каждого скрипта перечисляет его собственные переменные. | [Примеры](../../../examples/README.md) |
| `CODDY_TGFAKE_BIN` | `examples/gateway/tg_e2e_offline.sh`, `examples/shared/wake_e2e_common.py`, `examples/cli/capture_wake.py`, `external/ui/scripts/telegram-mini-app-check.mjs`; задаёт CI-джоба **Telegram stand (tgfake)** | Готовый бинарник tgfake, который запускается вместо сборки `github.com/EvilFreelancer/tgfake/cmd/tgfake` версии, закреплённой в `go.mod`. | [Интеграционные тесты с tgfake](../contributing/tgfake.md) |
| `GITHUB_TOKEN` | `.github/workflows/*.yaml` | Токен GitHub Actions, которым пользуются джобы релиза, образа и тега при слиянии. Бинарник его не читает, `coddy update` обращается к API релизов анонимно. | файлы workflow |
| `GO_WANT_MCP_HELPER`, `GO_WANT_MCP_MARKER`, `GO_WANT_TRUST_MARKER`, `GO_WANT_CONFIG_RELOAD_MCP`, `CODDY_MCP_MARKER_FILE`, `MCP_HELPER_TOKEN`, `TRUST_MARKER_FILE` | тесты MCP и доверия в `internal/mcp`, `internal/session` и `external/httpserver` | Заставляют тестовый бинарник перезапустить себя как MCP-сервер-заглушку и сообщить, где он запустился. | файлы тестов |
| `CODDY_NETX_PROXY_PARITY` | тесты `internal/netx` | Заставляет тестовый бинарник перезапустить себя дочерним процессом, который сравнивает прокси, через который `netx` устанавливает туннель, с прокси, через который `net/http` отправляет соседние запросы, при обоих заданных написаниях каждой переменной прокси. | файл теста |
| `CODDY_TEST_DOTENV_A`, `CODDY_TEST_DOTENV_B`, `CODDY_TEST_DOTENV_C`, `CODDY_EXPAND_TEST`, `CODDY_CHECK_TEST_PORT` | тесты `internal/config` | Фикстуры для загрузчика `.env`, раскрытия `${VAR}` и проверки `-t`. | файлы тестов |
| `CODDY_TEST_HOME`, `CODDY_TEST_WORKSPACE`, `CODDY_TEST_SESSIONS_ROOT`, `CODDY_TEST_SKILLS_DIR`, `CODDY_TEST_PREFERRED_SESSION_ID`, `CODDY_TEST_ACP_HELPER`, `CODDY_TEST_MCP_HELPER`, `CODDY_TEST_HTTP_SETTINGS_MCP_HELPER`, `CODDY_TEST_SLOW_MCP_STARTED`, `CODDY_PROJECT_MCP_STARTED` | BDD-харнесы и вспомогательные заглушки в `cmd/coddy`, `internal/agent`, `internal/mcp` и `external/httpserver` | Указывают перезапускающему себя тестовому бинарнику временный домашний каталог, рабочую папку и корень сессий сценария и дают MCP-серверу-заглушке сообщить о своём запуске. | файлы тестов |
| `RELEASE_SIGNING_KEY` | `cmd/releasesign`, `.github/workflows/release-binaries.yaml` | Секретный ключ, которым подписывается `SHA256SUMS` релиза; это секрет репозитория, работающий Coddy его не читает. | [Сборка](../contributing/build.md#подпись-релизов) |
| `SEC_SCANNERS`, `SEC_FAIL_TRIVY`, `SEC_FAIL_SEMGREP`, `SEC_FAIL_GOVULNCHECK`, `GOVULNCHECK_TAGS`, `SEC_DOCKER`, `SEMGREP_CONFIGS` | `scripts/security-scan.sh` | Какие сканеры AppSec запускает `make security`, где проходит порог (`CRITICAL` для находок trivy об уязвимостях и секретах, выключен для semgrep, вызов уязвимой функции для govulncheck), с какими тегами сборки govulncheck загружает код, разрешён ли закреплённый запасной вариант через docker и какие наборы правил из реестра загружает semgrep. | [Сканирование AppSec](../contributing/security-scanning.md) |
| `SEMGREP_APP_TOKEN` | `scripts/security-scan.sh`, передаётся semgrep | Необязательный токен реестра Semgrep. Снимает ограничения частоты для анонимных запросов и включает правила Pro. Пул-реквестам из форков он недоступен. | [Сканирование AppSec](../contributing/security-scanning.md) |

<!-- docsgen:source sha256=9922e373fadbc895 -->
