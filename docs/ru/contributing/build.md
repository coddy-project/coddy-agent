# Сборка Coddy из исходников

На этой странице подробно описана локальная сборка. Краткая версия - в разделе [Установка](../../../README.md#install) корневого **README**.

## Требования

- **Go** - **1.26** или новее, строка `go` из [`go.mod`](../../../go.mod). Строка `toolchain` рядом с ней (сейчас **`go1.27.5`**) задаёт самый старый релиз, с которым линкуется сборка при `GOTOOLCHAIN=auto` по умолчанию. CI и релизные архивы собираются ровно с ним, а более старый локальный `go` скачивает его при первом использовании. Более новый локальный Go или более новый патч в образе `golang:1.27`, с которого начинается Dockerfile, используется как есть, а это только добавляет исправления. С более старым релизом, вплоть до строки `go`, собирает только тулчейн при `GOTOOLCHAIN=local`. Поднимайте строку `toolchain` командой `go mod edit -toolchain=go1.27.N`, когда патч-релиз Go исправляет уязвимость, до которой доходит код (см. [Сканирование AppSec](security-scanning.md#инструментарий-go));
- **Git** - Makefile встраивает строку версии из тегов или `git describe`, если они доступны;
- **Node.js и npm** - нужны при сборке с **`http`** и **`ui`** вместе, потому что Makefile запускает **`ui-build`** (см. [`Makefile`](../../../Makefile)), чтобы получить ресурсы, которые подхватывает **`go:embed`**, а также для **`make test`** и **`make lint`**, которые запускают тесты vitest для SPA и его проверку TypeScript.

Необязательно:

- **`golangci-lint` v2.x** (собранный с Go **1.27** или новее) - для **`make lint`**. CI использует **`golangci/golangci-lint-action@v9`** (v6 поддерживает только golangci-lint v1, а v8 и новее требуют golangci-lint v2.1.0 или новее).

## Рекомендуемый полный бинарник (HTTP, веб-интерфейс, планировщик, память, консоль)

Соберите с **`memory`**, чтобы скомпоновать долговременную память (`external/memory`). Во время работы она включается ключом **`memory.enable`** в конфигурации (см. [`external/memory/README.md`](../../../external/memory/README.md)).

**HTTP-шлюз**, **встроенный SPA**, **планировщик**, **память**, **шлюз мессенджеров** (**`gateway`**, см. [`docs/surfaces/gateway.md`](../surfaces/gateway.md)) и **интерактивная консоль** (**`cli`**, **`coddy`** без аргументов в терминале, см. [`docs/surfaces/console.md`](../surfaces/console.md)) управляются тегами сборки Go. Один бинарник, который соответствует **Docker**-образу по умолчанию и включает все необязательные возможности, собирается так.

```bash
make build TAGS="http ui scheduler memory cli gateway swarm metrics browser desktop"
```

Результат - **`build/coddy`**.

Эквивалентный **`go build`** (после `ui-build`, если вы используете **`ui`**, или воспользуйтесь **`make build`**, который сам запускает **`ui-build`**, когда в **`TAGS`** есть и **`http`**, и **`ui`**).

```bash
make ui-build   # only when using -tags=...,ui,... with http; Makefile runs this for you on `make build`
VERSION="$(make -s print-version)"
REVISION="$(make -s print-revision)"
go build -tags=http,ui,scheduler,memory,cli,gateway,swarm,metrics,browser \
  -ldflags "-X github.com/EvilFreelancer/coddy-agent/internal/version.Version=${VERSION} -X github.com/EvilFreelancer/coddy-agent/internal/version.Revision=${REVISION}" \
  -o build/coddy \
  ./cmd/coddy/
```

[**Dockerfile**](../../../Dockerfile) следует той же схеме, передаёт теги через запятую в **`BUILD_TAGS`** (по умолчанию **`http,scheduler,ui,memory,gateway,cli,swarm,metrics`**) и, кроме флага версии **`X`**, убирает отладочные символы через **`-ldflags "-s -w ..."`**.

## Установка в PATH

**`make install`** копирует **`build/coddy`** в каталог из вашего **`PATH`**:

- если **`build/coddy`** уже есть (например, после **`make build TAGS="http ui scheduler memory cli gateway swarm metrics browser desktop"`**), он устанавливается как есть, без пересборки;
- если бинарника нет, **`make install`** сначала запускает **`make build TAGS="http ui scheduler memory cli gateway swarm metrics browser desktop"`**.

- **root** - **`/usr/local/bin/coddy`**, man-страница в **`/usr/local/share/man/man1`**;
- **не root** - **`~/.local/bin/coddy`** (убедитесь, что этот каталог есть в **`PATH`**), man-страница в **`~/.local/share/man/man1`**.

```bash
make build TAGS="http ui scheduler memory cli gateway swarm metrics browser desktop"
make install
```

## Пакеты дистрибутивов

**`make deb`** и **`make rpm`** собирают пакеты для Linux, которые публикует релиз; **`make brew`** генерирует для релиза Homebrew cask.

```bash
make deb
make rpm
```

Результат - **`dist/coddy_<version>_linux_<arch>.deb`** и **`.rpm`**. Сборку настраивают переменные из таблицы.

| Переменная | По умолчанию | Назначение |
|----------|---------|------|
| **`PKG_ARCHS`** | **`GOARCH`** хоста | архитектуры для упаковки, например **`"amd64 arm64"`** |
| **`PKG_TAGS`** | **`http ui scheduler memory cli gateway swarm metrics browser desktop`** | теги сборки упакованного бинарника |
| **`DIST_DIR`** | **`dist`** | куда кладутся пакеты |

```bash
make deb PKG_ARCHS="amd64 arm64"
make rpm PKG_TAGS="http cli"      # lean binary, no npm step
```

Рецепт лежит в **`packaging/nfpm.yaml`**, а запускает его **`scripts/build-packages.sh`**, который собирает в один каталог man-страницу (**`packaging/man/coddy.1`**), автодополнения оболочек (**`packaging/completions/`**), пользовательский unit systemd (**`packaging/systemd/coddy.service`**), maintainer-скрипты (**`packaging/scripts/postinstall.sh`**, **`preremove.sh`**), **`config.example.yaml`** и **`LICENSE`** и запускает над ним [nfpm](https://nfpm.goreleaser.com/). nfpm не входит в зависимости модуля. Скрипт берёт **`nfpm`** из **`PATH`**, если он там есть, а иначе получает закреплённую версию через **`go run`**, так что заранее ничего устанавливать не нужно.

Пользовательский unit устанавливается, но не включается, и сообщение после установки об этом говорит; каждый пользователь, которому нужен сервис, запускает **`coddy serve install`**. Системный сервис, системная учётная запись и файлы в **`/etc`** не создаются, потому что каждый пользователь хранит состояние в **`~/.coddy`**. Unit не пишется вручную. Его генерирует **`serve.PackagedUnitFile()`** (**`internal/serve/systemd.go`**), та же функция, которая записывает unit при установке скриптом, и **`TestPackagedUnitIsTheRenderedOne`** падает, пока **`packaging/systemd/coddy.service`** не совпадёт с ней байт в байт. Затем задание CI **Distribution packages** проверяет, что оба формата пакетов содержат этот файл и maintainer-скрипты.

Пакеты DEB и RPM требуют только **`ca-certificates`** для доверенных корневых сертификатов HTTPS, рекомендуют **`git`** и **`ripgrep`** и предлагают **`tmux`** и **`chromium`**. **`tar`** пакетам не нужен. Coddy работает без tmux; внутри него консольная сессия переживает закрытие терминала или обрыв SSH-соединения. Задание CI **Distribution packages** проверяет все три группы зависимостей в готовых пакетах.

Строки версий приводит к виду, подходящему обоим форматам, **`scripts/package-version.sh`** - rpm запрещает **`-`** в версии, а dpkg считает последний дефис началом ревизии Debian, поэтому **`1.0.8-5-gb6b7d31-dirty`** упаковывается как **`1.0.8+5.gb6b7d31.dirty`**, что принимают оба формата и оба сортируют после **`1.0.8`**.

### Cask для Homebrew

```bash
make brew VERSION=1.0.11
```

**`scripts/build-homebrew-cask.sh`** подставляет в **`packaging/homebrew/coddy.rb.tmpl`** версию и SHA-256 обоих архивов для macOS и записывает **`dist/coddy.rb`**. Архивы он хеширует в **`DIST_DIR`**, если они там есть (так бывает в задании релиза, сразу после кросс-компиляции), а иначе берёт их контрольные суммы из **`SHA256SUMS`** этого релиза на GitHub - cask закрепляет контрольные суммы, поэтому сгенерировать его можно только для версии, архивы которой уже существуют.

Текущий Homebrew не принимает cask по пути к файлу, поэтому сгенерированный файл пробуют через временный локальный тап. На Mac с Homebrew это выглядит так.

```bash
make brew-cask-check                                    # dist/coddy.rb from a local tap
make brew-cask-check BREW_TAP=coddy-project/coddy-agent # the published cask, by name
```

**`scripts/check-homebrew-cask.sh`** устанавливает cask, прогоняет по нему **`brew style`** и проверяет, что **`coddy -v`** печатает его версию, что бинарник ведёт в **`Caskroom`** и на нём не осталось атрибута **`com.apple.quarantine`**, что ссылки на man-страницу и оба автодополнения созданы и что **`coddy update`** называет **`brew upgrade --cask coddy`**, после чего запускает эту команду. В конце он удаляет cask и добавленный им тап, а **`--keep`** оставляет и то и другое. Режим разработчика Homebrew он не включает. Локальный тап он создаёт обычным каталогом, без **`brew tap-new`**, а **`brew style`** запускает с переменной **`HOMEBREW_DEVELOPER`** только для этой команды, потому что команда для разработчиков без неё включает этот режим насовсем.

Cask создаёт ссылки на **`coddy`**, **`coddy.1`** и оба скрипта автодополнения, поэтому релизные архивы **`darwin`** и **`linux`** содержат эти файлы рядом с бинарником. Он объявляет **`depends_on macos: :ventura`**, потому что начиная с Go 1.27 бинарник для darwin записывает минимальную версию 13, с cgo и без него, и на более старых версиях загрузчик его не принимает. Сценарий в [`features/homebrew_tap.feature`](../../../features/homebrew_tap.feature) сверяет cask с этим числом, поэтому следующий подъём тулчейна уронит тест, а не оставит страницу устаревшей. Шаг **`postflight_steps`** снимает с бинарника атрибут карантина, который Homebrew ставит на загрузку. Бинарник подписан ad-hoc и не нотаризован, и без этого шага Gatekeeper остановил бы его первый запуск. **`tmux`** cask рекомендует в своих **`caveats`**, а не объявляет зависимостью, потому что у **`depends_on`** в cask нет необязательной формы, а Coddy работает без tmux, так что cask его называет и ничего не устанавливает.

### Тап Homebrew

До пользователей cask доходит через тап [coddy-project/homebrew-coddy-agent](https://github.com/coddy-project/homebrew-coddy-agent), который ставится командой **`brew install coddy-project/coddy-agent/coddy`**. Его **`Casks/coddy.rb`** генерируется, и вручную его не правят.

```bash
make brew-publish VERSION=1.0.11
```

**`scripts/publish-homebrew-tap.sh`** клонирует тап, заменяет **`Casks/coddy.rb`** сгенерированным cask и пушит коммит **`coddy X.Y.Z`**. Тап движется только вперёд. Cask для релиза старше того, что уже лежит в тапе, пропускается, а cask, совпадающий с тем, что в тапе, ничего не меняет, поэтому перезапуск задания релиза для старого тега не откатит тап. Пуш, проигравший гонку с другим заданием релиза, повторяется поверх нового состояния тапа.

Задание релиза запускает скрипт после загрузки файлов релиза с приватной частью deploy key из секрета **`HOMEBREW_TAP_DEPLOY_KEY`**. У этого ключа есть право записи только в тап. SSH-ключи хоста GitHub скрипт берёт из **`api.github.com/meta`**. Без секрета шаг релиза останавливается с ошибкой уже после загрузки файлов, и тап остаётся на прошлом релизе, пока задание не запустят снова. Если запустить скрипт вручную без секрета, он пушит с вашими собственными учётными данными git. Затем workflow **Homebrew tap** ([`homebrew.yaml`](../../../.github/workflows/homebrew.yaml)) ставит cask по имени на macOS-раннере с текущим Homebrew и проверяет, что в нём только что опубликованный релиз или более новый. Тот же workflow запускается на пул-реквестах, которые меняют cask, скрипты или сам workflow, и там он ещё ставит cask, сгенерированный из этого чекаута. Ещё его запускают вручную, а раз в неделю он запускается сам, чтобы вовремя заметить релиз Homebrew, который перестал ставить cask из тапа.

Ключ один раз настраивает владелец организации. Сначала разрешите deploy keys для репозиториев организации в её настройках, раздел Member privileges, пункт Deploy keys. Затем сгенерируйте пару ключей и дайте публичной части право записи в тап.

```bash
ssh-keygen -t ed25519 -N "" -C "coddy-agent release workflow" -f ./tap_key
gh repo deploy-key add tap_key.pub --repo coddy-project/homebrew-coddy-agent --allow-write --title "coddy-agent release workflow"
```

Приватную часть сохраните в секрет этого репозитория, а оба файла удалите.

```bash
gh secret set HOMEBREW_TAP_DEPLOY_KEY --repo coddy-project/coddy-agent < tap_key
rm tap_key tap_key.pub
```

Больше ничего не нужно. **`tag-on-merge.yaml`** вызывает workflow релиза с **`secrets: inherit`**, а **`GITHUB_TOKEN`** Actions подставляет сам. Новый ключ заменяет старый так же, после этого старый deploy key удалите из тапа.

### Формула для Homebrew

```bash
make brew-formula VERSION=1.0.13
make brew-check VERSION=1.0.13
```

**`scripts/build-homebrew-formula.sh`** подставляет в **`packaging/homebrew/coddy-formula.rb.tmpl`** версию и SHA-256 архива **исходников** этого тега и записывает **`dist/formula/coddy.rb`**. Чтобы посчитать хеш, он скачивает архив, поэтому версия должна быть опубликованным тегом.

Этот файл - артефакт, который несёт пул-реквест в [homebrew/core](https://github.com/Homebrew/homebrew-core). Homebrew направляет туда программы командной строки с открытым кодом в виде формул, собираемых из исходников, а homebrew/cask оставляет для нативных приложений и программ, распространяемых только в бинарном виде, поэтому cask выше - наш собственный канал, а формулу мы подаём в homebrew/core. Формула собирает релизный набор тегов, поэтому к **`go`** в зависимостях сборки добавляется **`node`**, ведь встроенный SPA генерируется, а не хранится в репозитории.

**`scripts/check-homebrew-submission.sh`** (**`make brew-check`**) - предварительная проверка: наличие токена, пороги известности, релиз и сгенерированная формула. Если что-то мешает подаче, скрипт завершается с ненулевым кодом. Весь путь, включая расчёт известности, из-за которого сейчас нельзя подать формулу самим, описан в [homebrew.md](../getting-started/homebrew.md).

Что устанавливают пакеты и как они взаимодействуют с **`coddy update`**, описано в [install.md](../getting-started/install.md#пакеты-для-linux-deb-rpm) и [update.md](../getting-started/update.md#установки-которыми-владеет-пакетный-менеджер).

## Обновление из GitHub Releases

Про **`coddy update`**, имена файлов релиза и чем это отличается от **`make install`**, см. **[docs/getting-started/update.md](../getting-started/update.md)**.

## Облегчённая сборка (для ACP, бинарник меньше)

Обычный **`make build`** (пустой **`TAGS`**) не включает **`external/httpserver`**, встроенный интерфейс, **`external/scheduler`** и **`external/memory`**. **`coddy acp`**, основные инструменты и MCP при этом остаются.

```bash
make build
```

Используйте эту сборку, когда вам нужен только ACP через stdio, а зависимостей хочется меньше и без шага **`npm`**.

## Окно на рабочем столе (`coddy desktop`)

Окно - это команда обычного бинарника, а тег `desktop` входит в `FULL_TAGS`, поэтому оно есть в
каждом релизном бинарнике. `make desktop` - это `make build` с этим набором тегов:

```bash
make desktop            # build/coddy с релизным набором тегов
./build/coddy desktop
```

Он поднимает веб-интерфейс на loopback-порту, который запоминает домашняя папка агента, и открывает
на нём браузер семейства Chromium в режиме приложения, с собственным профилем браузера в
`<home>/desktop/profiles/`. Поверхность стоит 0,44 МиБ в бинарнике, где уже есть HTTP-сервер и SPA:
библиотека X11, которой окно управляется (`jezek/xgb`), там уже лежит ради картинок из буфера
обмена консоли, новым собирается только DBus-клиент значка в лотке.

Образ контейнера собирает тот же набор (`BUILD_TAGS` в `Dockerfile` и в
`.github/workflows/docker-build-push.yaml`), чтобы `coddy` был одной и той же программой, откуда
бы он ни приехал, хотя в контейнере и нет экрана, на котором открылось бы окно. Самой команде кроме `desktop` нужны `http` и `ui`, потому что она открывается на SPA, и сборка без
любого из трёх отвечает на `coddy desktop` строкой с перечислением тегов. Что это такое и как себя
ведёт: [Окно на рабочем столе](../surfaces/desktop.md).

Нативному окну macOS не нужны ни компилятор, ни инструменты командной строки Xcode. Оно отправляет
сообщения системным фреймворкам Cocoa и WebKit через рантайм Objective-C, к которому
[`purego`](https://github.com/ebitengine/purego) обращается без cgo, поэтому окно - обычный код на
Go, и собрать его может любая машина. При запуске окну нужна macOS 14 или новее для отдельного
постоянного хранилища WebKit, а также графическая сессия.

```bash
make build TAGS="http ui desktop"
./build/coddy desktop --window native
```

Отдельного тега сборки у окна нет. Его компилирует `desktop` на macOS, поэтому окно есть в любой
сборке под macOS, а набор `FULL_TAGS` одинаков на всех платформах. Все остальные платформы получают
заглушку. Сборка `GOOS=darwin` с другой машины тоже получает окно - так релиз и публикует оба
архива darwin с раннера Linux. Режим `auto` выбирает окно там, где оно собрано, и переходит к
браузеру, если версия macOS или графическая сессия не подходят. Задание тестов macOS открывает
настоящее окно WKWebView и управляет им, потому что кросс-компиляция не доказывает, что окно
открывается.

Браузерные проверки оболочки (`npm run check:desktop` в `external/ui`) гоняют настоящий бинарник:
вкладки, аккорды, ссылки наружу, меню и список вкладок, переживающий перезапуск. Ссылка наружу
уходит в заглушку открывалки этой машины, по одной на каждое имя, которое может вызвать лаунчер
(`xdg-open`, `open`), поэтому на рабочем столе оператора ничего не открывается, а проверка читает,
что открывалке передали. CI запускает её последним шагом задания **`Surface end-to-end tests`**,
после `check:transcript` и `check:files`. На одном из предыдущих шагов задание собирает
отдельный бинарник с тегами сборки `http ui swarm scheduler desktop`, потому что проверка проходит
по рельсу, а в урезанном бинарнике предыдущих проверок нет ни планировщика, ни окна.

Пакет `coddy` для Linux включает пункт меню и иконки, когда в `PKG_TAGS` указан `desktop`.
`make deb` и `make rpm` добавляют `packaging/desktop/coddy-desktop.desktop`, SVG и растровые
иконки из `packaging/desktop/icons/`. Урезанная сборка без `desktop` их не включает. Пакет
заменяет прежний `coddy-desktop`, чтобы менеджер пакетов передал ему владение файлами.

## Android (Termux)

```bash
make android TAGS="http ui scheduler memory cli gateway swarm metrics browser desktop"   # build/coddy-android-arm64, -amd64
make check-android                                              # go vet with GOOS=android, test files included
```

Сборка для Android - те же исходники с **`GOOS=android`** и cgo, слинкованные Android NDK с Bionic для arm64 и x86_64. Получается позиционно-независимый исполняемый файл, который указывает **`/system/bin/linker64`** как свой интерпретатор и требует только **`libc`**, **`libdl`** и **`liblog`**. Только такой файл Termux может запустить там, где он запускает каждую программу через линкер Android, а статический бинарник **`GOOS=linux`** этот линкер отвергает с **`has unexpected e_type: 2`**. Bionic даёт бинарнику то, что libc даёт любой программе, а именно собственные аргументы при запуске через линкер и резолвер Android. **`GOOS=android`** к тому же удерживает Go от системных вызовов, которые запрещает фильтр seccomp в Android. Go в любом случае линкует android/amd64 только через инструментарий C, а сборка без cgo обращалась бы к **`127.0.0.1:53`** за каждым хостом, поэтому **`internal/platform/android_nocgo.go`** останавливает её на этапе компиляции. Что видят пользователи, описано на странице [Android (Termux)](../getting-started/android.md).

**`scripts/android-cc.sh arm64|amd64`** выводит clang из NDK, которым пользуются обе цели, для API 24 (Android 7.0, самая старая версия, на которой работает Termux). NDK он берёт из **`ANDROID_NDK_HOME`**, **`ANDROID_NDK_ROOT`** или **`ANDROID_NDK`**, которые задают раннеры GitHub, а иначе самый новый NDK в SDK (**`sdkmanager "ndk;27.3.13750724"`** устанавливает версию, которая есть на раннерах).

В бинарнике, собранном вне Termux, нет ни одного из патчей, которые Termux накладывает на свой Go, поэтому оставшиеся поправки **`internal/platform`** делает во время работы. **`android_init.go`** запоминает путь к бинарнику, когда его запустил линкер, потому что **`/proc/self/exe`** в этом случае указывает на линкер, и направляет **`SSL_CERT_FILE`** и **`TMPDIR`** в префикс Termux; **`platform.AdaptCommand`** запускает дочерний процесс так, как это сделал бы **`termux-exec`**, то есть через линкер, если сам Coddy поднялся так же, и с **`/usr/bin/env`** и **`/bin/sh`** в shebang из префикса. Каждое место, которое строит **`exec.Cmd`**, вызывает **`AdaptCommand`** перед **`Start`**, а **`TestEverySpawnSiteAdaptsTheCommand`** падает на месте, которое этого не делает.

Решения принимают обычные функции в **`internal/platform/android.go`**, и на любом Unix-хосте их проверяют **`features/android_termux.feature`** и **`internal/platform/android_test.go`**. Файлы за **`//go:build android`** компилируют только **`make check-android`** и задание **Android cross-build** в проверках пул-реквеста. Это задание ещё и собирает оба релизных бинарника, проверяет, что каждый из них позиционно-независимый, указывает линкер Android и не требует библиотек, которых нет в Android, и выкладывает их как артефакты **`coddy-android-arm64`** и **`coddy-android-amd64`**, чтобы их можно было попробовать на устройстве до релиза.

## FreeBSD

```bash
make check-freebsd   # go build и go vet с GOOS=freebsd для amd64 и arm64, вместе с файлами тестов
make lint-freebsd    # golangci-lint по той же сборке
```

FreeBSD - те же исходники с **`GOOS=freebsd`** и без cgo, поэтому релизные архивы кросс-компилирует
хост любой платформы, а две команды выше проверяют типы и прогоняют по ним линтер. Чего такой хост
не компилирует никогда, так это BSD-половины файлов, разделённых по операционным системам, - ради
неё обе команды и существуют: проверка **`xucred`** в **`internal/localipc`**, **`statfs`** в
**`internal/platform`**, хранилище учётных данных Kimi в **`internal/llm`** и sysctl
**`kern.proc.pid`**, из которого **`external/desktop`** узнаёт родителя процесса, потому что
**`procfs`** во FreeBSD не смонтирована. Всё, что лежит над этими файлами, - код Linux. Окно
рабочего стола остаётся тем же клиентом X11 и D-Bus, а запись автозапуска - тем же файлом XDG.

Кросс-компиляция не доказывает, что бинарник работает, поэтому задание **FreeBSD build and native
tests** в проверках пул-реквеста делает и то, и другое. Оно запускает **`make check-freebsd`** на
раннере Linux, а затем кросс-компилирует бинарник и тестовые бинарники пакетов платформы и
запускает их внутри виртуальной машины FreeBSD (**`vmactions/freebsd-vm`**). Тестовые бинарники
собираются здесь, а не в машине, потому что в портах FreeBSD лежит тот Go, который закрепила их
ветка, а этот репозиторий собирается тем, который указан в **`go.mod`**.

Что видят пользователи, описано на странице [FreeBSD](../getting-started/freebsd.md).

## Строка версии (`LDFLAGS`, `print-version`)

Makefile задаёт следующее.

```text
LDFLAGS := -X github.com/EvilFreelancer/coddy-agent/internal/version.Version=$(VERSION) -X github.com/EvilFreelancer/coddy-agent/internal/version.Revision=$(REVISION)
```

**`VERSION`** определяется по git (тег на **HEAD**, иначе **`git describe`**, иначе **`dev`**). Вывести то же значение, которое встроит следующий **`make build`**, можно так.

```bash
make -s print-version
```

**`REVISION`** - коммит, на который указывает **HEAD** (**`git rev-parse --verify -q HEAD`**). Вне git и до первого коммита он пуст. Вывести его можно командой **`make -s print-revision`**. Сборка сама передаёт коммит в бинарник, потому что Go до 1.26 включительно проставляет собственный **`vcs.revision`** по ближайшему *каталогу* **`.git`**, а в git worktree **`.git`** - это файл. Go 1.27, который выбирает строка `toolchain`, проставляет коммит самого worktree, а для более старого тулчейна при **`GOTOOLCHAIN=local`** сборка по-прежнему сама передаёт коммит. Coddy, как и некоторые другие агентные инструменты, кладёт свои worktree в каталог внутри чекаута, поэтому бинарник, собранный в таком worktree, показал бы рядом со своей версией коммит внешнего чекаута в серии **`coddy_build_info`** и на странице **Настройки → Система**. Бинарник, собранный без этого флага (обычный **`go build`**), по-прежнему читает **`vcs.revision`**. **`scripts/build-packages.sh`** передаёт оба значения; релизный workflow, [**Dockerfile**](../../../Dockerfile) и формула Homebrew передают только версию, потому что собирают из чистого клона, из контекста сборки образа без **`.git`** или из архива исходников, где значение тулчейна верно или отсутствует.

Ручная команда, согласованная с **`make build`**.

```bash
go build \
  -tags=http,ui,scheduler,memory,cli,gateway,swarm,metrics,browser \
  -ldflags "-X github.com/EvilFreelancer/coddy-agent/internal/version.Version=$(make -s print-version) -X github.com/EvilFreelancer/coddy-agent/internal/version.Revision=$(make -s print-revision)" \
  -o build/coddy \
  ./cmd/coddy/
```

## **`TAGS` и `go build -tags`**

В **`Makefile`** список **`TAGS`** разделяется **пробелами**.

```bash
make build TAGS="http ui scheduler memory cli gateway swarm metrics browser desktop"
```

**`go build`** ожидает список **через запятую** (без пробелов).

```bash
go build -tags=http,ui,scheduler,memory,cli,gateway,swarm,metrics,browser ...
```

Порядок этих тегов не важен.

## Справочник тегов сборки

| Тег | Что включает | Документация |
|-----|---------|----------------|
| **`memory`** | Субагент долговременной памяти; с **`http`** - REST **`/coddy/sessions/{id}/memory/*`**; поведение во время работы переключается ключом **`memory.enable`** | [`external/memory/README.md`](../../../external/memory/README.md) |
| **`http`** | REST-шлюз в стиле OpenAI, который `coddy serve` запускает при **`httpserver.enable`**, **`/docs`**, **`/openapi.yaml`** | [`docs/reference/http-api.md`](../reference/http-api.md) · [`external/httpserver/`](../../../external/httpserver) |
| **`ui`** | Встроенный SPA на **`/`** (требует **`http`**; только с **`http`** **`/`** возвращает **404**) | [`docs/surfaces/web-ui.md`](../surfaces/web-ui.md) · [`DESIGN.md`](../../../DESIGN.md) |
| **`scheduler`** | Точки подключения демона планировщика, инструменты **`coddy_scheduler_*`**; с **`http`** - REST **`/coddy/scheduler`** | [`docs/operate/scheduler.md`](../operate/scheduler.md) · [`external/scheduler/README.md`](../../../external/scheduler/README.md) |
| **`cli`** | Интерактивная консоль (TUI) - **`coddy`** без аргументов в терминале | [`docs/surfaces/console.md`](../surfaces/console.md) · [`external/cli/`](../../../external/cli) |
| **`gateway.telegram`** | Адаптер Telegram-бота, который запускает **`coddy serve`** при **`gateways.telegram.enable`**; сессии на пользователя или группу, контроль доступа | [`docs/surfaces/gateway.md`](../surfaces/gateway.md) · [`external/gateway/`](../../../external/gateway) |
| **`gateway`** | Все адаптеры мессенджеров (надмножество **`gateway.telegram`**; включает будущие адаптеры Discord и Slack) | [`docs/surfaces/gateway.md`](../surfaces/gateway.md) |
| **`swarm`** | Релей без состояния, который объединяет узлы и запускается **`coddy serve`** при **`swarm.enable`** | [`docs/operate/swarm.md`](../operate/swarm.md) · [`external/swarm/`](../../../external/swarm) |
| **`metrics`** | Экспортёр Prometheus, который запускает **`coddy serve`** при **`metrics.enable`** (по умолчанию выключен); отдаёт **`/metrics`** на отдельном порту | [`docs/operate/monitoring.md`](../operate/monitoring.md) · [`external/metrics/`](../../../external/metrics) |
| **`desktop`** | Окно на рабочем столе: команда **`coddy desktop`**, оболочка вкладок, которую HTTP-сервер монтирует на `/desktop/` для процесса, открывшего окно, и бэкенд браузера, который его открывает. Рядом нужны **`http`** и **`ui`**; входит в **`FULL_TAGS`** и не входит в образ контейнера | [`docs/surfaces/desktop.md`](../surfaces/desktop.md) · [`external/desktop/`](../../../external/desktop) |

**`make test`** - экспресс-прогон всего дерева один раз со всеми необязательными модулями, включёнными в сборку (**`http,ui,scheduler,memory,cli,gateway,swarm,metrics,browser,desktop`**). CI запускает его один раз в задании **`Test suite (all tags)`**. **`make test-matrix`** перебирает все сочетания из списка **`TEST_TAG_SETS`** в [`Makefile`](../../../Makefile) как необязательную исчерпывающую локальную проверку; CI её не запускает. Отдельное задание **`Surface end-to-end tests`** запускает реальные бинарники, управляет консолью через pty (`examples/cli/cli_e2e_startup.py`) и проверяет браузерные интерфейсы. Задание **Telegram stand (tgfake)** запускает Telegram-бота на стенде с релизным бинарником [tgfake](tgfake.md) (`examples/gateway/tg_e2e_offline.sh`; запускаемый им бинарник собран с `gateway metrics`, и после чата скрипт опрашивает экспортёр). Задание **Docker image** собирает образ рантайма для **`linux/amd64`** и **`linux/arm64`**, платформ, которые публикует релиз, и проверяет, что в каждом варианте лежит бинарник его собственной платформы (**`make check-image`**, см. [Проверка платформ образа](../getting-started/docker.md#проверка-платформ-образа)). **`make test-race`** прогоняет всё дерево под детектором гонок Go со всеми тегами, кроме `ui`; CI запускает его на каждом пул-реквесте в задании **Race detector**, а `GOFLAGS=-count=3 make test-race` локально повторяет каждый тест, чтобы поймать редко проявляющуюся гонку. Две группы можно запускать отдельно. **`make test-cache`** - группа кеша промптов (спецификации `features/prompt_cache_*.feature` и тесты `TestPromptCache*`, входят в `make test`; они проверяют, что каждый запрос отправляет провайдеру, байт в байт на протяжении сессии), а **`make test-perf`** - группа производительности (бенчмарки файлов `perf_test.go`, никогда не входят в `make test`; они измеряют время работы, которую повторяет каждый ход, и стоимость контекста сессии над собственными правилами этого репозитория в виде `system-tokens`, `request-tokens` и `duplicate-rules`).

В Windows запускайте Make через Git Bash. Цели сборки и установки используют суффикс исполняемых файлов Go (`coddy.exe`), в том числе для бинарника, который запускает `make docs`. `.gitattributes` сохраняет окончания строк LF в текстовых файлах, включая CSS для проверок исходников и встроенную документацию Markdown. Запускайте `GOFLAGS=-p=4 make test`, чтобы дочерним процессам MCP и PowerShell хватало времени на запуск. Задание CI для Windows проверяет адаптеры правил, SPA и весь набор Go-тестов с тегами релизной сборки.

Фикстуры экранируют родные пути Windows в JSON и YAML, а проверки упаковки принимают чекауты с CRLF. Проверки прав доступа POSIX в Windows не применяются; тесты, которые вызывают сбои через права на каталоги или файлы Unix, там пропускаются (и при запуске от root). Проверки символических ссылок пропускаются, только если Windows не даёт права на их создание; чтобы выполнить их, включите режим разработчика или запустите терминал с повышенными правами. Проверки ресурсов Docker охватывают и чекауты Git с `core.symlinks=false`, читая режимы ссылок из индекса. Тест preview-сервера, который удаляет каталог, открытый через `os.Root`, выполняется только на POSIX; в Windows перед удалением корневого каталога нужно остановить сервер предпросмотра.

Проверки документации принимают ограждения блоков кода с CRLF и измеряют текст SVG с окончаниями строк LF, поэтому преобразование строк при чекауте в Windows не меняет генерируемую опись ресурсов.

## Релизные бинарники (CI)

Для каждого git-тега SemVer **`X.Y.Z`** на **`main`** workflow [**Release binaries**](../../../.github/workflows/release-binaries.yaml) (отдельный от Docker CI) загружает архивы в соответствующий **GitHub Release**.

| Архив | Платформа |
|---------|----------|
| **`coddy_X.Y.Z_linux_amd64.tar.gz`** | Linux x86_64 |
| **`coddy_X.Y.Z_linux_arm64.tar.gz`** | Linux arm64 |
| **`coddy_X.Y.Z_android_arm64.tar.gz`**, **`coddy_X.Y.Z_android_amd64.tar.gz`** | Android arm64 и x86_64, под Termux (см. [выше](#android-termux)) |
| **`coddy_X.Y.Z_freebsd_amd64.tar.gz`**, **`coddy_X.Y.Z_freebsd_arm64.tar.gz`** | FreeBSD x86_64 и arm64 (см. [выше](#freebsd)) |
| **`coddy_X.Y.Z_windows_amd64.zip`** | Windows x86_64 (**`coddy.exe`**) |
| **`coddy_X.Y.Z_darwin_amd64.tar.gz`** | macOS Intel |
| **`coddy_X.Y.Z_darwin_arm64.tar.gz`** | macOS Apple Silicon |
| **`coddy_X.Y.Z_linux_amd64.deb`**, **`coddy_X.Y.Z_linux_arm64.deb`** | Debian, Ubuntu и производные |
| **`coddy_X.Y.Z_linux_amd64.rpm`**, **`coddy_X.Y.Z_linux_arm64.rpm`** | Fedora, RHEL, openSUSE и производные |
| **`coddy.rb`** | Homebrew cask для архивов macOS этого тега; тот же файл коммитится в тап [coddy-project/homebrew-coddy-agent](https://github.com/coddy-project/homebrew-coddy-agent) |
| **`SHA256SUMS`** | Контрольные суммы всех архивов и пакетов выше |
| **`SHA256SUMS.minisig`** | Подпись этого списка ([Подпись релизов](#подпись-релизов)) |

Все архивы, включая оба darwin, собирает одно задание на раннере Ubuntu. Окно на рабочем столе
обращается к Cocoa и WebKit через рантайм Objective-C, поэтому `CGO_ENABLED=0 GOOS=darwin`
кросс-компилирует его, как и любую другую цель, и релизу не нужны ни раннер macOS, ни инструменты
командной строки Xcode. При запуске нативному окну по-прежнему нужна macOS 14; на более старых
версиях macOS режим `auto` использует браузер.

Архивы **`.tar.gz`** содержат рядом с бинарником man-страницу и автодополнения оболочек; пакеты оборачивают бинарники Linux, которые только что собрало то же задание, а не компилируют свои, поэтому в **`.deb`**, **`.rpm`** и **`.tar.gz`** одного тега лежат побайтно одинаковые исполняемые файлы.

Теги соответствуют полному набору возможностей: **`http`**, **`ui`**, **`scheduler`**, **`memory`**, **`cli`**, **`gateway`**, **`swarm`**, **`metrics`**. Ручной запуск, когда тег уже существует, выглядит так.

```bash
gh workflow run "Release binaries" --ref X.Y.Z -f tag=X.Y.Z
```

### Подпись релизов

Workflow подписывает **`SHA256SUMS`** секретным ключом из секрета репозитория **`RELEASE_SIGNING_KEY`** через **`cmd/releasesign`**, а **`coddy update`** проверяет подпись открытыми ключами из **`releaseSigningKeys`** (**`internal/update/checksum.go`**). Подпись сделана в формате minisign, и её можно проверить командой **`minisign -Vm SHA256SUMS -P <public key>`**. Доверенный комментарий называет тег релиза, поэтому подписанный список старого релиза не пройдёт за новый. Релиз начиная с **`firstSignedRelease`** без верной подписи отклоняется.

Задание официального релиза останавливается до загрузки файлов, если секрет отсутствует или его ключу не доверяет механизм обновления. Команда подписи проверяет подпись по открытым ключам, включённым в сборку, прежде чем записать **`SHA256SUMS.minisig`**. Пустой список открытых ключей не отключает обязательную проверку. Форк без секрета может публиковать неподписанные релизы. Официальный механизм обновления не проверяет подлинность релизов другого репозитория.

Чтобы создать ключ, выполните первую команду, добавьте напечатанный ею открытый ключ в **`releaseSigningKeys`** и сохраните секрет.

```bash
go run ./cmd/releasesign keygen coddy-release-signing.key
gh secret set RELEASE_SIGNING_KEY --repo coddy-project/coddy-agent < coddy-release-signing.key
```

GitHub не отдаёт секрет обратно, поэтому храните файл отдельно от сети или считайте, что потерянный ключ заменяется, а не восстанавливается. Чтобы заменить ключ, добавьте новый открытый ключ перед старым в список ключей и выпустите сборку, подписанную старым ключом. Переключите секрет, когда у тех, кто обновляется, уже будет эта сборка. Бинарник доверяет только тем ключам, которые несёт сам.

Подпись останавливает того, кто может загружать файлы в релиз. Загрузить файлы в релиз можно с помощью утёкшего токена или через скомпрометированный шаг другого задания. Того, кто может запустить workflow этого репозитория с секретом, она не останавливает.

## Сканирование AppSec

**`make security`** прогоняет над чекаутом гейт безопасности проекта - trivy (уязвимости зависимостей, секреты; ошибки конфигурации только в отчёте), semgrep (SAST) и govulncheck (уязвимости Go, до которых доходит код, включая стандартную библиотеку закреплённого инструментария), - с теми же версиями и порогами, что и workflow [**Security scan**](../../../.github/workflows/security.yaml) на пул-реквестах. **`make sec-report`** сканирует, не падая на находках. Отчёты кладутся в **`dist/security/`**. Как запускаются сканеры, параметры гейта и разбор находок описаны на странице [Сканирование AppSec](security-scanning.md).

## **`go install` из основного репозитория**

```bash
go install github.com/EvilFreelancer/coddy-agent/cmd/coddy@latest
```

Так компилируется то, что модуль собирает по умолчанию, **без** ваших локальных **`TAGS`**. Чтобы получить известный набор возможностей (HTTP, веб-интерфейс, планировщик, память, консоль, шлюз мессенджеров), клонируйте репозиторий и используйте **`make build TAGS="http ui scheduler memory cli gateway swarm metrics browser desktop"`** (или **`go build -tags=...`**, как выше).

<!-- docsgen:source sha256=687c096353b678b4 -->

<!-- docsgen:source sha256=37ccd508c511c3ca -->

<!-- docsgen:source sha256=7fb04183f9f47ff3 -->

<!-- docsgen:source sha256=00fc680573fa2664 -->

<!-- docsgen:source sha256=a249f5489492581f -->

<!-- docsgen:source sha256=c7b8baffb7d39b77 -->

<!-- docsgen:source sha256=2109e031f784cfe7 -->

<!-- docsgen:source sha256=6fcd137e3633f235 -->

<!-- docsgen:source sha256=16fbe546901a25f9 -->

<!-- docsgen:source sha256=37e7450392c1d29f -->

<!-- docsgen:source sha256=ae11f17f4132b660 -->

<!-- docsgen:source sha256=68a85b615f57d383 -->

<!-- docsgen:source sha256=c5ca0f78b80ecaf1 -->

<!-- docsgen:source sha256=73f6b802a9e84d81 -->

<!-- docsgen:source sha256=991b6ff0fdcbcc8f -->

<!-- docsgen:source sha256=d7ce75c04ca293eb -->

<!-- docsgen:source sha256=141a3d6b0b8df6a6 -->

<!-- docsgen:source sha256=17bee40ac3b1c1d9 -->

<!-- docsgen:source sha256=b89fc47d10aa046a -->

<!-- docsgen:source sha256=2a83dc0715dc3834 -->

<!-- docsgen:source sha256=fea71a8290cbd36d -->

<!-- docsgen:source sha256=6773ef31a02356bd -->

<!-- docsgen:source sha256=ee74861cc151efa4 -->

<!-- docsgen:source sha256=bdf1d74fa3a56da3 -->

<!-- docsgen:source sha256=04b6b263d46d10c3 -->

<!-- docsgen:source sha256=4d6a951664c5e887 -->

<!-- docsgen:source sha256=9797967256c0613a -->

<!-- docsgen:source sha256=925eea9d22db0c2c -->

<!-- docsgen:source sha256=062b7d63b863c24b -->

<!-- docsgen:source sha256=42236fa979f30826 -->

<!-- docsgen:source sha256=ed8a53b83113b931 -->

<!-- docsgen:source sha256=2092f72cee27fdfb -->

<!-- docsgen:source sha256=7cfc1a97ed13389b -->

<!-- docsgen:source sha256=8ebd03b84cd3aea9 -->

<!-- docsgen:source sha256=b9ccddb29d99ce01 -->

<!-- docsgen:source sha256=72569e43f5ce929b -->

<!-- docsgen:source sha256=21cd5dab286e6e8d -->

<!-- docsgen:source sha256=e101f7dd66f6ee8d -->

<!-- docsgen:source sha256=ace2f03e88601abb -->

<!-- docsgen:source sha256=cab1955e6038cf03 -->

<!-- docsgen:source sha256=a65a9fe331f24238 -->

<!-- docsgen:source sha256=d04fdb8c6062bf98 -->

<!-- docsgen:source sha256=6cf5fcf7a191e3b0 -->

<!-- docsgen:source sha256=fd0560c433138bc5 -->

<!-- docsgen:source sha256=90f3ffc862f65d90 -->

<!-- docsgen:source sha256=74b1ba5277c58ecf -->

<!-- docsgen:source sha256=0e5111d08a68b6aa -->

<!-- docsgen:source sha256=b87802ac922769c4 -->

<!-- docsgen:source sha256=92f4673bc76ca151 -->

<!-- docsgen:source sha256=001bfc9e6ae20e87 -->

<!-- docsgen:source sha256=5ba45e3f8b3e8416 -->
