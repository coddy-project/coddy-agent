# Агент ReAct - проектная спецификация

## Роль в Coddy

Coddy устроен как **харнес плюс исполняющий движок**. Этот документ описывает движок:

- **цикл ReAct** в `internal/agent`, который превращает промпты и инструменты в ходы с потоковой передачей;
- поведение **агента для программирования** по умолчанию - реестр инструментов, режимы `agent`, `plan` и `ask`, проверки разрешений.

Тот же харнес может работать с более узким набором инструментов или с другими клиентами (автоматизация, а не только IDE).

Описанные ниже поток ReAct и контракт сообщений остаются неизменными для любой сессии, работающей по ACP.

## Что такое ReAct?

ReAct (Reasoning + Acting) - агентная парадигма, в которой LLM чередует:
- **Мысль** - внутреннее рассуждение о том, что делать дальше;
- **Действие** - вызов инструмента или вывод результата;
- **Наблюдение** - получение результата действия.

Исходная статья - https://arxiv.org/abs/2210.03629

## Реализация цикла ReAct

### Структура системного промпта

Шаблоны лежат в **`internal/prompts/agent.md`**, **`plan.md`** и **`ask.md`** (по умолчанию встроены, переопределяются через **`prompts.dir`**). Они используют Go **`text/template`**.

![Запрос, который Coddy отправляет модели, сверху вниз: определения инструментов, блоки системного сообщения, история и контекст хода. Для каждого блока указано, что его меняет.](../../assets/diagrams/system-prompt.png)
*Логические блоки запроса. Внизу показан прежний формат; модели Responses с динамическими инструкциями получают указания Coddy отдельно от пользовательских данных.*

Для моделей Responses с `dynamic_instructions` первым элементом `input` идёт сообщение с ролью
`developer`. В нём находятся текст шаблона режима, постоянные правила проекта, заметки сессии,
сведения об окружении, контекст хуков `SessionStart` и `UserPromptSubmit` и постоянные инструкции
интерфейса. Определения инструментов передаются отдельно в `tools`. Изменения этих данных могут
по-прежнему менять префикс.

Правило Worktree из веб-интерфейса и каталог из **встроенного** шаблона не входят в первый
элемент. Если Worktree включён в веб-интерфейсе и доступен в репозитории Git, правило передаётся
в динамических инструкциях ещё до `worktree_open`. На следующем шаге модель получает новый
каталог. При смене каталога Coddy перечитывает инструкции проекта. Если
они отличаются, меняется и префикс. Шаблон из `prompts.dir` продолжает выводить `{{.CWD}}` там,
где он указан, поэтому смена каталога всё ещё меняет его ведущий текст. В репозитории Git эта
строка может дублировать актуальный путь из контекста хода. `prompts.dir` заменяет шаблон режима,
но не меняет размещение блоков, которые добавляет Coddy.

Без динамических инструкций строка с каталогом и правило Worktree остаются на прежних местах.
Официальный эндпоинт Codex получает системный текст в элементе `developer`, а другие эндпоинты
Responses без этой возможности получают его в поле `instructions` верхнего уровня.

После рендеринга порядок примерно повторяет markdown-файлы.

```
You are Coddy, an AI coding agent ...   identity line, see "Agent identity" below
Working directory: {{.CWD}}
{{.SubagentRole}}                       ## Your role as a subagent, in a child session only
## Mode: Agent | Plan | Ask             capabilities, how to work, how to plan
                                        (plan mode lists {{.DiscardedPlans}} here)
{{.Subagents}}                          the subagent catalog, when the session may spawn
{{.Skills}}                             ## Slash commands: the skill catalog and the load_skill hint;
                                        a /name body rides in the user message, load_skill returns one
{{.PlanContext}}                        agent mode: the plan an approved turn implements
{{.Rules}}                              AGENTS.md and DESIGN.md of the agent home, then of the
                                        workspace, then the rules that always apply
## Project instructions
{{.Instructions}}                       the files of instructions.files
## Session memory
{{.Memory}}                             the session's notes

<environment_context>                   appended outside the template
<os>...</os>
<arch>...</arch>
<shell>...</shell>
</environment_context>
## Hook context                         appended: SessionStart and this turn's UserPromptSubmit
...                                     appended: the surface block of the web UI or a messenger
```

Блок окружения добавляется вне настраиваемого шаблона, поэтому собственный промпт не может случайно потерять сведения об ОС и оболочке.

Coddy отправляет полные имена, описания и схемы разрешённых инструментов через отдельное поле инструментов в запросе. Встроенные шаблоны режимов, памяти и проверки цели не дублируют каталог Markdown в системном промпте. Собственные шаблоны по-прежнему могут выводить `{{.Tools}}`; тогда каталог добавляется в системный промпт вместе с отдельными определениями инструментов. Разрешения и выполнение инструментов не меняются.

Оценка контекста учитывает полные сериализованные определения инструментов, включая имена и описания, а также каталог, если его выводит собственный шаблон. Раньше оценка учитывала только входные схемы инструментов в дополнение к каталогу. После исправления категория инструментов может занимать больше токенов в оценке, хотя встроенный системный промпт стал короче.

### Системный промпт заморожен на весь ход

**`buildSystemPromptParts`** (**`internal/agent/system_prompt.go`**) собирает системное сообщение в
начале хода. Обычные шаги повторяют его байт в байт. Сообщение может измениться при смене рабочей
папки, сжатии контекста, смене набора инструментов или продолжении после запроса разрешения.
Шаблон, который выводит время или чек-лист, рендерится на каждом шаге (см. следующий раздел).

Причина в кеше промптов у провайдера. Провайдер кеширует запрос по **префиксу** (сначала определения
инструментов, затем сообщения с начала), и первый байт, отличающийся от предыдущего запроса,
выбрасывает всё закешированное после него. Системное сообщение стоит перед всем диалогом, поэтому
часы с секундами или строка чек-листа, которую только что переписал инструмент, раньше заставляли
историю в пятьдесят тысяч токенов выглядеть новой при каждом запросе. Шлюз Alibaba кеширует блоками
по 1024 токена; отличие внутри первого блока оставляет **`cached_tokens`** нулевым, сколько бы
одинаковой истории ни шло дальше.

### Блок контекста хода

Coddy собирает `<turn_context>` перед отправкой запроса в **`internal/agent/turn_context.go`**.
Блок не сохраняется в транскрипте. Его размещение зависит от адаптера:

| Формат запроса | Что отправляет Coddy |
| --- | --- |
| Прежний формат | Одно замыкающее сообщение `user`: время, сведения о репозитории Git, текущий чек-лист в режиме Agent, выполняющиеся фоновые задачи и дополнительные данные. |
| Responses с динамическими инструкциями | Поле `instructions` верхнего уровня: указания Coddy, время и проверенные сведения о рабочей папке. Coddy передаёт число пунктов чек-листа и идентификаторы фоновых задач, которые выполняются или стоят в очереди. Если нужный инструмент доступен, модель может прочитать подробности через `coddy_todo_plan_read` или `background_list`. Инструмент `background_output` читает вывод задачи по идентификатору. |
| Пользовательские данные при динамических инструкциях | Coddy добавляет элемент `user` в конец запроса, только если есть что передать: непроверенные пути или имена ссылок Git, данные панели браузера, вывод хука `FirstPrompt`, контекст промпта расширения или сведения о чек-листе и задачах, которые модель не может прочитать инструментами. У этого текста те же полномочия, что у обычного сообщения с ролью `user`. |
| Responses с `lossless_replay` и неизменными инструкциями | Неизменные инструкции и компактный элемент `user` с актуальным состоянием. Первый элемент содержит все группы, последующие - только изменившиеся. |

Время фиксируется при сборке системного промпта и используется до следующей сборки. В проверенные
сведения о Git входят текущий каталог, основная копия, ветка по умолчанию (если известна) и признак
связанного worktree. Для встроенного шаблона вне репозитория Git Coddy также передаёт проверенный путь в динамических
`instructions`. Если путь не прошёл проверку, инструменты всё равно разрешают относительные
пути от текущего каталога. Точный путь показывает `print_tree` без аргумента `path`, если этот
инструмент доступен. Для пользовательских шаблонов этот запасной механизм вне Git не включается
автоматически.

`dynamic_instructions` и `lossless_replay` - отдельные возможности Responses. Изменение только
динамических `instructions` не меняет отпечаток упорядоченного входа. Замыкающий элемент `user`
оставляет предыдущий префикс прежним, но входит в отпечаток исходного запроса. Если в
воспроизводимой истории этого элемента нет, Coddy не может повторить непрозрачные элементы ответа
и использует обычный транскрипт. Это не то же самое, что промах кеша: совпадение отпечатка не
гарантирует попадания в кеш провайдера.

В режиме с неизменными инструкциями Coddy хранит новый элемент состояния вместе с завершённым ответом в приватных файлах сессии. Если совпадают префикс, запись ассистента в транскрипте и привязка к провайдеру, Coddy сначала повторно отправляет элемент состояния, а затем исходные элементы ответа. Если группы нет, её состояние не меняется. Пустая группа сбрасывает прежнее состояние. Произвольные временные данные в эту историю не попадают.

В режиме с неизменными инструкциями Coddy проверяет загруженные доверенные хуки перед тем,
как продолжить цепочку повторной передачи. Проверка охватывает хуки, настроенные на вызовы
инструментов и запуск субагентов.
Если изменилась действующая конфигурация хуков, Coddy начинает новую цепочку. Для хуков проекта
Coddy также проверяет скрипты в рабочей папке, на которые распространяется расписка. Для
пользовательских хуков Coddy учитывает в отпечатке их загруженные объявления. Если изменить
скрипт пользовательского хука, но не его объявление, Coddy не начнёт новую цепочку.

Coddy не запускает хуки для расчёта отпечатка и не использует их прежние решения. Каждый новый
вызов инструмента Coddy проверяет по действующим правилам выполнения. Coddy отправляет полный
блок данных рантайма, если не может определить политику хуков или если синхронные хуки могут
перехватить вызов каждого доступного инструмента, который читает нужные данные рантайма.

**Правила, которое активирует вызов инструмента**, в блоке нет. Это glob-правило, чей шаблон
совпадает с файлом, который вызов читает или пишет, или вложенные **`AGENTS.md`** и **`DESIGN.md`**
папок, в которые вызов заходит. Такое правило передаётся в **результате этого вызова** (**`toolCallRules`**, **`internal/agent/rules_activation.go`**)
и хранится в собственном поле **`Rules`** строки транскрипта, чтобы вывод, который показывает интерфейс
и который заменяет вытеснение результатов, оставался выводом самого инструмента; с содержимым оно
соединяется только на той же границе отправки (**`withToolRules`**). Записанное один раз вместе с
результатом, правило повторяется байт в байт каждым следующим запросом, тогда как блок отправлял бы
его заново на каждом шаге, а системный промпт следующего хода вобрал бы его в себя. Правило, которое
модель уже может прочитать с тем же текстом (в более раннем результате или сообщении, которое ещё
отправляется), повторно не прикрепляется; правило, которое убрало сжатие контекста или чей файл с тех
пор изменился, возвращается со следующим подходящим вызовом, а вызов над самим документом правила не
получает его обратно как правило. Блоки правил и инструкций самого системного промпта рендерятся один раз на поколение правил
сессии (**`standingParts`**, **`session.RulesPrompt`**), поэтому **`AGENTS.md`**, изменённый посреди
сессии, тоже не сдвигает **`messages[0]`**; сжатие контекста начинает следующее поколение.
См. [Правила и кеш промптов](../features/rules.md#правила-и-кеш-промпта).

Если пользовательский шаблон ссылается на **`{{.UTCNow}}`** или **`{{.TodoList}}`**, Coddy заново
рендерит его перед каждым вызовом модели. Из контекста хода при этом исключаются **и время, и
чек-лист**, даже если шаблон использует только одну переменную. Остальные применимые разделы
добавляются. Проверка смотрит на текст шаблона, поэтому достаточно упоминания даже в ветке,
которая не выполнится. Без этих ссылок время и список задач не меняют ведущий системный текст.

Для `turn_context` нет файла шаблона или настройки. Coddy определяет оболочку, порядок разделов
и то, какие данные нельзя повышать до уровня инструкций. Добавить данные можно так:

- [Расширение API v2](../features/extensions.md#api-расширений-v2) объявляет
  `contributes.prompt_context` и возвращает текст `context` из `prompt.context` для выбранных
  режимов. Coddy вызывает включённый бэкенд при сборке контекста хода. На каждый вызов даётся
  две секунды; текст больше 16 КиБ отбрасывается. Расширение добавляет данные, не заменяя
  разделы Coddy и не повышая уровень доверия к тексту.
- [Хук `FirstPrompt`](../features/hooks.md) может добавить данные в первый принятый ход. Он не
  вызывается перед каждым шагом. Контекст хуков `SessionStart` и `UserPromptSubmit` попадает в
  системное сообщение и может изменить ведущий префикс.
- Интерфейс, реализованный на Go, может передать раздел `session.PromptRunOpts.SurfaceTurnContext`
  на один ход. Так работает панель браузера. Это не поле для произвольного текста в метаданных
  HTTP-запроса. Как у расширения и `FirstPrompt`, текст передаётся как пользовательские данные.

### Вторая половина - вытеснение результатов

Стабильный системный текст сохраняет только начало префикса. Вытеснение результатов
(**`internal/agent/result_eviction.go`**) заменяет результаты плейсхолдерами в середине
истории запроса. Для `read` и `grep` порог **`compaction.result_eviction.start_percent`**
(по умолчанию 50) откладывает вытеснение по давности только при явно заданном
`max_context_tokens`, сохранённом при создании транспорта запроса. Если лимит не
задан или транспорт может перейти на другую модель, вытеснение по давности
работает без порога. Правила вытеснения порциями не меняются
(**`resultEvictionBatch`**). Coddy оценивает заполнение по истории до вытеснения,
поэтому замена результатов не может опустить оценку ниже порога.

Результаты `read` и `grep` могут устареть и ниже порога, если их затрагивает изменение,
внесённое встроенным файловым инструментом. Для этого нужны записанные пути чтения или поиска
и записанные пути, затронутые изменением.
Для инструментов просмотра порог по-прежнему рассчитывается по обычному окну контекста.
При включённых `result_eviction.enable` и отдельной настройке `command_preview` подходящий
новый текстовый вывод `run_command` сокращается с первой отправки, если `keep_result` доступен
при выполнении. Результат должен занимать не меньше 8192 байт и превышать `min_result_bytes`.
Если хук добавил текст к результату, Coddy передаёт его целиком.
В сокращённом выводе остаются до 1024 байт с каждого конца, обрезанные по границам UTF-8,
и непрозрачный идентификатор. Давность и `start_percent` на него не влияют. Старые и уже
отправленные строки, включая сокращённый вывод, остаются без изменений при смене настроек.
Прямой вызов `keep_result` только с `command_id` возвращает сохранённый исходный вывод как
новый результат инструмента, не запуская команду повторно и не меняя прежний сокращённый вывод.
Идентификатор действует в сессии, пока сжатие не уберёт исходную строку; уже обрезанные байты
восстановить нельзя.
Если провайдер отклоняет запрос как слишком большой,
Coddy отключает порог до конца хода (**`Agent.evictionForced`**). При сжатии внутри
хода (**`compact_in_turn.go`**) строка сводки начинается с промпта этого хода.

Когда сводку составляет модель сессии, **`compact_cached.go`** собирает запрос из истории
диалога для этого хода до границы сжатия и добавляет задание на сводку отдельным сообщением только
в этот запрос. В транскрипт оно не попадает. Провайдер может повторно использовать совпавший префикс, если он ещё в кеше.
Если в момент сжатия включены `command_preview` и `restore_on_compaction`, а также `result_eviction.enable`, Coddy может добавить пропущенный вывод команд в запрос на сводку к той же модели с кешированным префиксом. Coddy добавляет текст в пределах свободного бюджета входных токенов, начиная с самых свежих результатов, если `keep_result` доступен и разрешён. Уже восстановленные результаты пропускаются, команды не запускаются заново, дополнительные проходы не создаются. Другая модель, запасной запрос с плоским транскриптом и нативное сжатие ACP не получают этот текст. Прежний сокращённый вывод не меняется. Дополнение может отправить конфиденциальный пропущенный вывод провайдеру сессии и увеличить число некешированных входных токенов и задержку. Сводка всё равно передаёт не все детали. Высокая доля попаданий в кеш не доказывает, что модель помнит эти детали. При неизменном кешированном префиксе новый текст в конце запроса может снизить процент попаданий. Оба переключателя по умолчанию выключены. Сочетания настроек и практический выбор описаны на странице [compaction.md](../features/compaction.md).

### Как прочитать попадание в кеш

Провайдеры сообщают закешированную долю запроса как
**`usage.prompt_tokens_details.cached_tokens`** (OpenAI-совместимые) или
**`cache_read_input_tokens`** (Anthropic). Coddy хранит её в
**`llm.Response.CachedInputTokens`**, части **`llm.Response.InputTokens`**, которое считает
весь промпт так же, как **`prompt_tokens`** у OpenAI, поэтому у Anthropic **`input_tokens`**,
**`cache_creation_input_tokens`** и **`cache_read_input_tokens`** складываются. Оба значения Coddy
пишет в лог для каждого вызова.

```
export CODDY_LOG_LEVEL=debug   # or logger.levels: {agent: debug}
# msg="llm call usage" input_tokens=6044 cached_input_tokens=5120 output_tokens=12
```

Низкое значение **`cached_input_tokens`** на соседних шагах может указывать на изменение
префикса, но само по себе этого не доказывает. Если провайдер не прислал это поле, Coddy
покажет ноль независимо от того, использовался ли кеш.

### Представление агента

**Каждый системный промпт, который отправляет Coddy, начинается с названия продукта.** Это предложение лежит в **`internal/prompts/identity.go`** как **`prompts.Identity`** (**`"You are Coddy, an AI coding agent."`**), а ставит его туда **`prompts.WithIdentity`**.

Зачем это нужно. LLM-шлюз не может отличить одного OpenAI-совместимого клиента от другого по протоколу, поэтому шлюзы определяют источник трафика, сравнивая **начало системного промпта** с таблицей известных продуктов (**`"You are Claude Code…"`**, **`"You are Cline…"`**). Раньше Coddy начинал промпт с общей фразы и поэтому был не виден в такой аналитике. Считайте **`prompts.Identity`** опубликованным контрактом. Шлюзы ищут подстроку **`you are coddy`**, и если её переформулировать, Coddy молча выпадет из их отчётов, пока они не подстроятся.

Где она применяется:

- **`buildSystemPrompt`** (`internal/agent/system_prompt.go`), последний шаг перед разбивкой контекста; покрывает режимы "Агент", "План" и "Чат", собственный шаблон пользователя из **`prompts.dir`** и запасной вариант рендеринга;
- **`buildCompactionRequest`** (`internal/agent/compact.go`), потому что суммаризатор - отдельный запрос со своим системным промптом;
- вспомогательные HTTP-промпты, то есть генерация названия чата (`external/httpserver/coddy_coddy.go`) и улучшение промпта (`external/httpserver/enhance_prompt.go`); шаблон субагента памяти (`external/memory/prompts/memory_agent.md`) рендерит `buildSystemPromptParts` через `PromptTemplate` его дочерней сессии, поэтому он сам по себе начинается со строки представления.

Тесты закрепляют два свойства (`internal/prompts/identity_test.go`, `internal/agent/identity_prompt_test.go`):

1. маркер попадает в **первые 220 символов**, потому что именно этот префикс проверяет шлюз, и длинный **`{{.CWD}}`** не должен его вытеснить;
2. строка встречается **ровно один раз**. Встроенные шаблоны уже начинаются с **`You are Coddy, …`**, поэтому **`WithIdentity`** находит маркер и возвращает их нетронутыми, не добавляя сверху вторую строку представления.

Собственному шаблону из **`prompts.dir`** **не** нужно называть Coddy, строка добавляется в его начало автоматически.

### Вызов инструментов через Function Calling API

Современные LLM поддерживают нативный вызов функций и инструментов. Агент использует его вместо
текстового ReAct-промптинга:

1. Инструменты описываются объектами JSON Schema и передаются в API LLM;
2. LLM возвращает структурированные запросы на вызов инструментов (а не сырой текст);
3. Агент выполняет запрошенные инструменты;
4. Результаты добавляются в диалог как сообщения с ролью `tool`;
5. LLM продолжает рассуждать с результатами инструментов в контексте.

Такой подход надёжнее разбора текста, и его поддерживают все крупные провайдеры
(OpenAI, Anthropic, Ollama с совместимыми моделями).

### Структура сообщений диалога

```
messages: [
  { role: "system",    content: <system_prompt> },
  { role: "user",      content: <user_prompt> },
  { role: "assistant", content: "", tool_calls: [{ id: "call_1", name: "read", args: {...} }] },
  { role: "tool",      tool_call_id: "call_1", content: <file_contents> },
  { role: "assistant", content: "", tool_calls: [{ id: "call_2", name: "write", args: {...} }] },
  { role: "tool",      tool_call_id: "call_2", content: "OK" },
  { role: "assistant", content: <final_answer> }
]
```

### Шаги цикла

```
1. BUILD_MESSAGES
   - Load applicable skills and project rules for current context (separate prompt sections)
   - Build system prompt once for the turn (`buildSystemPromptParts`: template + TemplateData; the built-in templates print neither the clock nor the todo checklist, the turn context block carries them)
   - Skill bodies are already in the history: on Run entry, before the user turn is persisted, Run appends the body of each skill the typed text invokes as `/name` to that message as a `<coddy_attachment kind="skill">` element (`invokedSkillBlocks`), so later requests replay the same bytes and the prefix cache holds. Surfaces leave the element out of the transcript (`mention.ForDisplay`, `stripCoddyAttachments.ts`); queued follow-ups get their skill bodies the same way.
   - Prepend system to session history (user turn already persisted on Run entry)

2. LLM_CALL
   - Send messages + tool definitions to LLM provider
   - Receive response: may contain text + tool_calls

3. STREAM_RESPONSE
   - For each text chunk: send session/update(agent_message_chunk)
   - For each tool_call: send session/update(tool_call, status=pending)

4. EXECUTE_TOOLS (if any tool calls)
   - For each tool_call sequentially inside one assistant message:
     a. Send session/update(tool_call_update, status=in_progress)
     b. If requires permission: session/request_permission -> wait for response
     c. Execute tool (built-in or MCP)
     d. Send session/update(tool_call_update, status=completed|failed, content=result)
     e. Append tool result to conversation history

5. REFRESH_TURN_CONTEXT
   - messages[0] is not rewritten: the system message stays as the turn rendered it, and what moved since (wall clock, todo checklist, running background tasks) is rebuilt by `buildTurnContext` and appended after the history at the send boundary
   - A template under `prompts.dir` that prints `{{.UTCNow}}` or `{{.TodoList}}` is the exception: it is re-rendered before every call, and its block carries no clock or checklist
   - An automatic compaction or a workspace switch re-renders the system message for the new history or workspace, and a turn resumed after a permission prompt renders it again on entry; no other step of the turn does
   - Next loop iteration repeats from step 2

6. CHECK_COMPLETION
   - If no tool calls in last response -> DONE (stopReason: end_turn)
   - If turn_count >= max_turns -> DONE (stopReason: max_turns;
     the turn's stop notice names the key that set the limit). max_turns defaults
     to 165; an explicit 0 disables the step limit
   - Otherwise -> back to step 2

   Loop guard (**`agent.loop_guard`**, default on) can end the turn earlier:
   - A streamed response repeating the same passage **`loop_stream_repeat_cycles`** times
     in a row (answer text or reasoning) has its stream cancelled. The repeated run is
     stripped from the stored message, so it is never replayed to the model.
   - A tool call repeated **`loop_tool_repeat_limit`** times with identical canonical
     arguments is not executed; the model gets a result explaining why.
   - Either case first nudges the model to change course, up to **`loop_nudge_max`**
     times, then -> DONE (stopReason: agent_refused) with a notice.

   Recovery attempts and transport retries draw from the **`llm_retry_max`**
   shared budget (default 3). The initial model request for a step is not
   charged; each extra attempt or recovery, the provider recovery excepted,
   consumes one slot; the budget resets
   when the model makes progress (a tool call or an answered followup) — it is
   not a lifetime cap on all LLM calls in a turn. Per-strategy limits apply
   independently of the budget:

   - **Transport retries.** The resilient wrapper repeats on HTTP 429, 408,
     500, 502, 503, 504 and 529 (overloaded), on an overload the provider
     reports inside the stream (an error object whose decoded `type` or `code`
     says so: `service_unavailable_error`, `overloaded_error`,
     `server_is_overloaded`, or a numeric 503 or 529; the words of its message
     decide nothing), and on transport failures that left no output with the
     caller; each retry consumes one slot. The Codex, Anthropic and
     OpenAI-compatible streams read the same fields, and an overload that
     names no number counts as a 503. Any other in-band error is read by its
     numeric `code` (a number or a numeric string) on each of those streams:
     it is retried when the code is one of those statuses and is final
     otherwise, whatever status or connection phrase its message holds. A
     status is also read from the text of
     an untyped error, as a number with no digit in front of it (`529 `, not
     the end of `1529 tokens`). A cancellation, an unknown host, and any
     failure after output was emitted stay final. The Responses API's own
     failure events, `response.failed` (its error object rides on the
     response) and the flat `error` event (its `code` is a field of the
     event), are read by the same fields, so an overload there counts as a
     503 as well; any other failure they report is an untyped error, named by
     its `code` in front of its message and read by that text as above.
   - **First-token re-issue.** A streamed call the first-token guard
     (**`llm_first_token_timeout_ms`**) cuts with **nothing produced** is
     re-issued at most once, using a normal **`max_turns`** iteration. The
     re-issue is skipped after output was emitted or the caller cancelled.
     Consumes one slot.
   - **Empty-assistant re-issue.** A step that returns neither answer text nor
     a tool call is replayed once as the identical request; the empty assistant
     turn is removed from the LLM-facing message slice (the transcript keeps
     it, with signed thinking preserved). A reply stopped at `max_tokens` is
     not replayed: the same request would hit the same cap, and the
     output-limit recovery below handles it. Consumes one slot.
   - **Wording nudges.** If the re-issue also comes back empty, up to
     two nudges (**`maxEmptyAssistantContinuations`**) are sent, each consuming
     one slot and a normal **`max_turns`** iteration. The plain replay uses
     a normal iteration too; transport retries stay inside that iteration.
     The nudge projection also removes the empty assistant message from the
     LLM-facing history. If an auto-compaction rebuilds that history between
     attempts, the pending recovery projection and the nudges that still stand
     at its end are restored; a provider recovery rebuilds nothing, it runs the
     request that failed again. Signed reasoning stays in the transcript. After the budget or nudge limit is exhausted the turn
     ends with **`StopReasonRefused`**.
   - **Output-limit recovery.** A step that stops at `max_tokens`
     (`finish_reason: "length"`) does not end the turn and is never replayed,
     because the same request would hit the same cap. It is answered with a
     message appended at the end of the history, local to the request and
     never persisted, chosen by what the step left behind (output_limit.go):
     - Nothing to act on (no visible text, no tool call - only thinking, or
       nothing): **`outputLimitNudge`** - keep the reasoning short, split a
       large file write or edit into several smaller tool calls. The empty step
       stays in the transcript and is left out of every request of the turn.
     - Visible text that stops partway: **`outputLimitContinueNudge`** -
       continue exactly where it stopped without repeating, keep the step
       short. The text stays in the transcript and in the history, because the
       user read it. The continuation is the next assistant message, and the
       cut one is stored marked `truncated` (`llm.Message.Truncated`), both
       exactly as streamed, the whitespace at the join included
       (`session.StripAssistantContent`); a truncated text takes no placement
       markers of shared files, and the message that completes the answer
       closes with them.
       No event marks the seam: a live surface appends the chunks to the
       message it is drawing. These readers of the transcript join the two
       with nothing between, passing over a step that came back empty between
       them (`session.FollowsTruncated`): every history built from the
       transcript - the next turn's, and a rebuild within the turn after a
       compaction (`foldSplitAnswers` in `buildMessages`); a reloaded
       transcript in the
       web UI (`transcriptFromMessages.ts`), which keeps them apart only where
       the stream drew them apart - the continuation began with thinking of its
       own, or a notice stands between them; and the answer a turn hands over - a subagent's report,
       the reply of a non-streaming request, the Stop hook's
       `last_assistant_message` (`session.ContinuedAnswer`, without the
       placement markers). A paged read of the history never starts or ends a
       page between them (`session.PageMessages`). A replay to the console, an
       ACP client or a `--remote` console and an export show the parts as the
       messages they are stored as. Telegram and Pachca read
       nothing back: they stream the whole answer into one message. The goal
       supervisor's digest of a turn (`goal_digest.go`) does not join them: it
       reads each assistant message on its own, so the parts before the last
       are steps of the turn and the last part alone is its closing claim.
       Assistant messages that follow each other without that mark (the text
       before a cut-off tool call and the step after it, an answer a provider
       failure cut off and the step run again after it) are joined in the
       history with a blank line, so a later turn never sends two assistant
       messages in a row, which chat templates that insist on alternation
       refuse; a step with signed reasoning keeps its message. An answer of its
       own a provider failure cut off is not marked `truncated`: the stream
       ended wherever the failure hit it, and the step run again starts the
       answer over as often as it goes on from the last character. A part of a
       continued answer a provider failure cut off is marked: the step run
       again is asked to go on from it, so it stays one text with the rest.
       The requests of the turn itself are not touched: the local message
       stands between the two there.
     - A last tool call the output limit cut off (**`cutOffToolCall`**): its
       arguments are there and are not a whole JSON document. Empty arguments
       are a call that takes none and runs. **`cutOffToolCallNudge`** names the tool (a
       plain identifier only), says the call was cut off and not run, and asks
       for several smaller calls. Only the last call can be cut; an earlier
       call that does not parse is a model error and runs, and fails, as
       before. The cut call never runs - no permission prompt, no hooks - and
       is left out of the stored assistant message, so the tool-call pairing
       stays whole and no provider is sent half a JSON document. Its pending
       row closes as `failed` and its record in the tool-call store says why.
       The calls before it were written whole and run in order; their results
       come first, then the message.

     The history only grows at its end, so the cached prefix is untouched. The
     loop keeps one ordered list of the messages that stand at the end of the
     working history (**`standing`**): every recovery appends the message it
     sent, in the words it was sent in, and a step that leaves text or a tool
     call in the history clears it, since what came before was answered. A
     history rebuilt from the transcript between the attempts (an
     auto-compaction, or the compaction after a refused request) puts that list
     back (**`restoreRecoveries`**) and leaves the empty steps out again. At most
     **`maxOutputLimitRecoveries`** (2) cut-off steps in a row. Each consumes
     one slot and a normal **`max_turns`** iteration (on the last iteration the
     turn ends on the output limit, not on the step limit), so
     `llm_retry_max: 0` turns it off. A follow-up and a step that is not cut
     off reset the count; a cut-off step that also ran whole calls does not,
     though those calls restart the allowance. Subagents and scheduled runs
     take the same path. When the retries are spent the turn ends with
     **`StopReasonMaxTokens`** and a notice (**`outputLimitNotice`**).
   - **Provider recovery.** A call that failed because of the provider's lane
     (**`llm.IsTransientProviderError`**: an answer with HTTP 408, 500, 502,
     503, 504 or 529; an in-band error, on each of those three streams, that
     is an overload by the fields above or that carries one of those
     statuses as its numeric `code` - an in-band error of another kind, such
     as an `api_error` that names no status, stays final; a cut or
     silent stream - an event cut inside its JSON included, a stream frame that
     is not JSON at all not - output already emitted or not; a 429 is left to
     the wrapper and the limit wait)
     does not end the turn. The answer text and
     reasoning already streamed are kept as an assistant message without tool
     calls, a **`notice`** row goes to the UI log, and after a pause
     (**`providerRecoveryDelay`**: 5x then 20x **`llm_retry_base_ms`**, or a
     longer **`Retry-After`**, capped at 2 minutes) the step runs again on a
     fresh allowance as the request that failed, byte for byte, so the
     provider's cached prefix holds (issue #520): the working history is not
     rebuilt from the transcript, which would bring back the steps that came
     back empty and drop the messages the recoveries sent. When text was kept,
     the kept answer and an LLM-facing nudge to continue are appended to it.
     The nudge stands at the end of the history like the messages of the other
     recoveries (and like the loop guard's nudge), so a compaction before the
     step runs again puts it back after the kept answer instead of ending the
     request on that answer. At most **`maxProviderRecoveries`** (2) in a row; a successful call resets
     the count. Uses a normal **`max_turns`** iteration. It takes no slot of
     the shared budget: its own count bounds it, and `llm_retry_max: 0` turns
     it off.
   - **Overflow recovery.** A call the provider refused as larger than the
     model's window (**`llm.IsContextOverflow`**) with nothing streamed yet
     compacts the turn and runs the step again, once per step
     (**`maxOverflowRecoveries`**; a successful call resets it): earlier turns
     when a regular split fits the limit the refusal revealed, otherwise the
     steps of the turn itself, behind the prompt (**`internal/agent/compact_in_turn.go`**).
     It forces result eviction past its **`start_percent`** gate for the rest
     of the turn (**`Agent.evictionForced`**), writes a **`notice`** row, and
     uses a normal **`max_turns`** iteration. A second refusal of the same
     step, a fold that fails or has nothing to fold, and
     **`compaction.auto_enable: false`** end the turn with
     **`contextOverflowError`**.

   An explicit **`llm_retry_max: 0`** disables all of the above except the
   overflow recovery, which is a compaction and not a retry of the same
   request. The
   `loop_guard`, Stop hooks, fallback models, and `wait_for_limit_reset` are
   independent policies, each governed by their own settings.

   At `logger.level: debug`, each LLM call completion logs
   `msg="llm call finished"` with `provider_attempts` (total inner adapter
   calls including transport-layer retries), `transport_retries`, `call_reason`
   (one of `step`, `empty_reissue`, `empty_nudge`, `output_limit_nudge`,
   `first_token_retry`, `provider_recovery`, `loop_guard`, `quota_reset_wait`,
   `stop_hook`, `queued_followup`, `codex_continue`, `context_compaction`, `responses_context_compaction`,
   `context_overflow_recovery`), and
   `retries_remaining` (budget slots left after this call). Записи о завершении и расходе токенов
   также содержат `session` и возрастающий в пределах процесса `call_id`.
   При включённом debug для компонента агента `request_latency.go` записывает
   связанные тайминги локальной работы, HTTP и запуска инструмента без
   содержимого запроса. Границы этапов и ограниченное синтетическое сравнение
   описаны в разделе
   [Длинная сессия начинает работать медленнее](../getting-started/troubleshooting.md#a-long-session-becomes-slower).

   Если потоковый вызов перестаёт отвечать, Coddy ограничивает ожидание двумя
   тайм-аутами. Если модель ничего не прислала, Coddy прерывает вызов по
   тайм-ауту ожидания первого токена (**`llm_first_token_timeout_ms`**). По
   умолчанию Coddy ждёт 90 с, а для Codex с уровнем рассуждения `high`, `xhigh`,
   `max` или `persistent` - 5 мин. В режиме Ultra срок зависит от уровня, который Coddy отправляет
   модели. Для `high`, `xhigh` и `max` лимит времени на паузы при ограничении
   частоты запросов остаётся прежним. Первый непустой фрагмент скрытого рассуждения
   останавливает таймер. Его текст в историю не попадает. Если сервер после
   первых байтов ничего не присылает 5 мин, Coddy прерывает ответ по тайм-ауту
   простоя потока (**`llm_stream_idle_timeout_ms`** в **`internal/llm/transport.go`**).
   Coddy сохраняет уже показанный пользователю текст как при усечении ответа и
   завершает ход с сообщением о зависании. Модель с **`stream: false`** присылает
   ответ целиком, и оба тайм-аута к ней не применяются. Такой вызов ограничивает
   только **`providers[].timeout_ms`**. Транспорт закрывает соединение, если
   другая сторона перестаёт отвечать на пинги HTTP/2.

7. FINAL_RESPONSE
   - Send session/prompt response with stopReason
```

## Поведение в разных режимах

### Режим "Агент"

Встроенный **`agent.md`** описывает поведение агента (качество, оболочки, задачи, git worktree). Инструкции о задачах ссылаются на инструменты **`coddy_todo_plan_*`** и **`coddy_todo_item_*`**, которые модель получает через отдельное поле инструментов в запросе. В блоке **Git worktrees** для worktree указан каталог **`.coddy/worktrees/<branch>`**. Этот же каталог HTTP-интерфейс использует при переключении рабочей папки ([Сессии](../features/sessions.md#git-worktree)); без этого блока модель выбирает место сама и оставляет неотслеживаемую папку в корне репозитория.

Типичные встроенные инструменты (без инструментов из пространств имён MCP):

- `read`, `keep_result`, `write`, `edit`, `apply_patch`, `glob`, `grep`, `print_tree`;
- `websearch`, `webfetch`, `http_request`;
- `run_command` и фоновые инструменты (`background_list`, `background_output`, `background_wait`, `background_stop`, `background_reap`);
- изменения файловой системы - **`mkdir`**, **`rm`**, **`rmdir`**, **`touch`**, **`mv`** (часть из них может требовать разрешённых путей);
- чек-лист сессии - **`coddy_todo_plan_read`**, **`coddy_todo_plan_replace`**, **`coddy_todo_plan_archive`**, **`coddy_todo_item_add`**, **`coddy_todo_item_remove`**, **`coddy_todo_item_update`**, **`coddy_todo_item_move`**;
- все инструменты MCP-серверов (имена вида **`serverName__toolName`**).

### Режим "План"

Встроенный **`plan.md`** оставляет набор инструментов **реестра** по умолчанию ориентированным на чтение (в объявленном наборе нет встроенных инструментов записи и инструментов задач **coddy**). **`run_command`** и все инструменты **MCP** из настроенных серверов по-прежнему доступны для исследования.

Типичные встроенные инструменты, доступные LLM (разрешённый список реестра):

- `read`, `keep_result`, `glob`, `grep`, `print_tree`;
- `websearch`, `webfetch`, `http_request` (только `GET` и `HEAD` без тела запроса, отправки файлов и параметра `output_file`);
- `run_command` с `background_list`, `background_output`, `background_wait`, `background_stop`;
- `plan_write`, `plan_list`, `plan_read`.

Полный список задаёт **`internal/agent.ToolSetForMode("plan")`** ([Режимы работы](../features/modes.md#plan)).

Плюс инструменты MCP (**`serverName__toolName`**). Разрешённый список проверяется и при выполнении, поэтому вызов, повторённый из истории, который называет инструмент вне списка, не выполняется, а отклоняется с уведомлением о режиме "План". Когда пора переходить к реализации, промпты велят переключить клиент в режим **`agent`**.

### Режим "Чат"

Встроенный **`ask.md`** предписывает отвечать по репозиторию и вебу без изменений. Список реестра (**`internal/agent.ToolSetForMode("ask")`**) включает **`read`**, **`keep_result`**, **`glob`**, **`grep`**, **`print_tree`**, **`websearch`**, **`webfetch`**, **`http_request`**, **`question`**, **`load_skill`**, **`coddy_docs_search`**, **`coddy_docs_read`** и **`run_evals_tool`**. Для `http_request` действуют те же ограничения на методы и аргументы, что и в режиме "План". Оболочка, инструменты плана, задач и конфигурации и **`spawn_agent`** недоступны. Включённые инструменты подключённых MCP-серверов доступны напрямую и из скриптов; запись через MCP технически не запрещена. При выполнении Coddy сверяет вызовы встроенных инструментов со списком разрешённых, а имена инструментов MCP передаёт модулю MCP. В режиме "Чат" ни упоминание плана, ни метаданные **`runPlanSlug`** не запускают план. В этом режиме нельзя вызвать `spawn_agent`, поэтому запущенные через него субагенты не наследуют режим "Чат". Если сессия доступна только на чтение, субагент памяти может только читать воспоминания и получает три инструмента из шести (**`memory.ToolNames(true)`**, [memory.md](../features/memory.md)).

## Спецификация встроенных инструментов

Встроенные инструменты, их аргументы, разрешение, которое нужно каждому, и режимы, в которых он доступен, перечислены на странице [Инструменты](../reference/tools.md). Модель получает схему **`InputSchema`** из конструктора каждого инструмента в **`internal/tools`** и в необязательных пакетах, а **`internal/tools.NewRegistryFor`** собирает из них реестр.

## Формат обновления плана

Клиенты получают уведомления `session/update`, у которых поле **`sessionUpdate`** равно **`plan`**, со структурированными **`entries`**. Когда сохранение сессий включено, инструменты списка задач также сохраняют активный чек-лист в бандле в **`todos/active.md`** (зеркально **`FormatPlanMarkdown`** / **`ParsePlanMarkdown`**).

Пример содержимого уведомления.

```json
{
  "sessionUpdate": "plan",
  "entries": [
    { "content": "Read current auth module", "priority": "high", "status": "pending" },
    { "content": "Analyze JWT requirements", "priority": "high", "status": "pending" },
    { "content": "Write new auth implementation", "priority": "medium", "status": "pending" },
    { "content": "Update tests", "priority": "low", "status": "pending" }
  ]
}
```

По мере работы агента записи плана обновляются.
```json
{ "content": "Read current auth module", "priority": "high", "status": "completed" }
```

## Обработка ошибок в цикле ReAct

- Ошибка API LLM - попытки берутся из общего бюджета шага `agent.llm_retry_max` (по умолчанию 3, явный 0 отключает); повторы транспорта, повторная отправка после тайм-аута первого токена, восстановление после пустого ответа и восстановление после упора в предел вывода делят один пул; бюджет сбрасывается, когда инструменты продвигают работу, и не ограничивает все вызовы LLM за весь ход;
- Поток LLM завис (после первых байтов ничего не приходит в течение `llm_stream_idle_timeout_ms`) - частичный ответ сохраняется, ход завершается ошибкой с указанием зависания; повтор в пределах оставшегося общего бюджета выполняется, только если ничего не было доставлено;
- Если корректный поток Responses завершается с причиной `content_filter`, Coddy сохраняет текст, который пропустил фильтр. Уже объявленные вызовы инструментов, которые нельзя выполнить из-за фильтра, получают в сессии статус `failed`. Coddy не включает их в историю, которую передаёт модели;
- Ошибка выполнения инструмента - ошибка возвращается как наблюдение, следующий шаг решает LLM;
- Отказ в разрешении - возвращается наблюдение "permission denied";
- Тайм-аут инструмента - после настроенного тайм-аута возвращается наблюдение "timeout";
- Слишком длинный контекст - старые сообщения сжимаются в сводку, работа продолжается со сводкой;
- Отмена - все операции прерываются, возвращается причина остановки `cancelled`.
