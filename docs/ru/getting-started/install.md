# Установка Coddy

Скрипты установки и лендинг - **https://coddy.dev/**

## Установка одной командой

**Linux / macOS**

```bash
curl -fsSL https://coddy.dev/install.sh | bash
```

**Windows (PowerShell)**

```powershell
irm https://coddy.dev/install.ps1 | iex
```

**Android (Termux)** - тот же **`install.sh`** скачивает сборку для Android; см.
[Android (Termux)](#android-termux).

**FreeBSD** - тот же **`install.sh`** скачивает сборку для FreeBSD; см. [FreeBSD](#freebsd).

Если **`~/.coddy/config.yaml`** нет, скрипт создаёт его из **`config.example.yaml`** релиза.

В Linux, FreeBSD и macOS скрипт ставит не только бинарник. В архиве релиза рядом с **`coddy`** лежат
man-страница и автодополнения для bash и zsh, поэтому они попадают в каталог **`share`** того же
префикса (**`~/.local/bin`** → **`~/.local/share`**), а установка на уровне пользователя затем
записывает один защищённый блок в rc-файл вашей login-оболочки.

| Что делает блок | Зачем |
|---|---|
| добавляет каталог установки в **`PATH`** | новая оболочка ничего не знает о **`~/.local/bin`** |
| добавляет каталог данных в **`MANPATH`** | чтобы **`man coddy`** находил страницу |
| добавляет каталог автодополнений в начало **`fpath`** zsh и регистрирует **`_coddy`** | zsh ищет только в системных каталогах |
| подключает файл автодополнения bash | **`bash-completion`** может быть не установлен |

**`coddy update`** обновляет эти файлы вместе с бинарником, поэтому **`man coddy`** и дополнение по
Tab никогда не отстают от работающего релиза (см. [update.md](update.md#man-страница-и-автодополнения-рядом-с-бинарником)).

При каждом запуске блок переписывается между своими маркерами, а не дописывается, поэтому
повторный запуск установщика никогда его не дублирует. Чтобы пропустить блок, передайте
**`--no-shell-setup`**. Системный префикс (**`--install-dir /usr/local/bin`**) блока не получает
вовсе, потому что эти каталоги уже есть в **`PATH`**, в пути поиска man и в **`fpath`** zsh по
умолчанию.

```bash
source ~/.zshrc   # or open a new terminal
coddy -v
```

Скрипт не устанавливает юнит systemd. Чтобы в Linux **`coddy serve`** работал как сервис вашей
учётной записи, выполните **`coddy serve install`**, когда в конфигурации появится ключ провайдера.
Команда записывает **`~/.config/systemd/user/coddy.service`** для бинарника, который поставил скрипт,
включает этот юнит и запускает его в **`~/Coddy`**. Об этом скрипт и сообщает в конце работы. См.
[руководство по сервису](../operate/serve.md#как-пользовательский-сервис-systemd-в-linux).

## Пакеты для Linux (deb, rpm)

Каждый релиз рядом с архивами публикует **`.deb`** и **`.rpm`** для **x86_64** и **arm64**, так
что Coddy можно поставить так же, как остальную систему, и так же удалить. На машине, которую вы
администрируете, выбирайте этот путь вместо скрипта установки. Файлы учитывает база пакетов,
man-страница и автодополнения оболочки подключаются за вас, а `coddy update` знает, что спорить с
вашим пакетным менеджером не нужно.

В [репозитории пакетов Coddy](https://repo.coddy.dev/) доступны 10 последних стабильных версий для
**amd64** и **arm64**. Пакеты RPM и индексы APT и DNF подписаны. Следуйте инструкции по подключению
на странице репозитория. Прежде чем доверять ключу подписи, убедитесь, что его отпечаток совпадает с
**`615DC82EB0F9199D2D5F3648AD063F6A44F984FA`**. После подключения репозитория установите Coddy командой
**`sudo apt install coddy`** или **`sudo dnf install coddy`**.

Пакет релиза можно установить и вручную.

**Debian, Ubuntu и производные дистрибутивы**

```bash
curl -fsSLO https://github.com/coddy-project/coddy-agent/releases/latest/download/coddy_1.0.10_linux_amd64.deb
sudo apt-get install ./coddy_1.0.10_linux_amd64.deb
```

**Fedora, RHEL, openSUSE и производные дистрибутивы**

```bash
curl -fsSLO https://github.com/coddy-project/coddy-agent/releases/latest/download/coddy_1.0.10_linux_amd64.rpm
sudo dnf install ./coddy_1.0.10_linux_amd64.rpm
```

Замените **`1.0.10`** на нужный релиз, а на 64-битном ARM замените **`amd64`** на **`arm64`**. На
[странице релизов](https://github.com/coddy-project/coddy-agent/releases) перечислено, что
опубликовал каждый тег, а **`SHA256SUMS`** рядом с файлами покрывает и пакеты.

```bash
sha256sum -c --ignore-missing SHA256SUMS
```

Пакеты DEB и RPM требуют только **`ca-certificates`** для доверенных корневых сертификатов HTTPS,
рекомендуют **`git`** и **`ripgrep`** и предлагают **`tmux`** и **`chromium`**. **`tar`** пакетам
не нужен. Coddy работает без tmux; внутри него консольная сессия переживает закрытие терминала или
обрыв SSH-соединения.

Чтобы установить пакет без рекомендуемых зависимостей, добавьте **`--no-install-recommends`** к
команде **`apt-get install`** или **`--setopt=install_weak_deps=False`** к команде **`dnf install`**.

### Что устанавливает пакет

| Путь | Что |
|------|------|
| **`/usr/bin/coddy`** | Полный бинарник (**`http`**, **`ui`**, **`scheduler`**, **`memory`**, **`cli`**, **`gateway`**, **`swarm`**, **`metrics`**) |
| **`/usr/share/man/man1/coddy.1.gz`** | **`man coddy`** |
| **`/usr/share/bash-completion/completions/coddy`** | автодополнение bash |
| **`/usr/share/zsh/site-functions/_coddy`** | автодополнение zsh |
| **`/usr/lib/systemd/user/coddy.service`** | пользовательский юнит systemd для **`coddy serve`**, установлен и **не включён** |
| **`/usr/share/doc/coddy/config.example.yaml`** | отправная точка для **`~/.coddy/config.yaml`** |
| **`/usr/share/doc/coddy/LICENSE`**, **`copyright`** | лицензия |

Пакет ни для кого не включает юнит, и в нём нет ни системного сервиса, ни системной учётной записи,
ни файлов в **`/etc`**. Конфигурация, сессии, скилы и учётные данные остаются в **`~/.coddy`**
пользователя, который запускает Coddy, поэтому один установленный пакет обслуживает всех
пользователей машины, у каждого своё состояние, и что запускать - консоль, HTTP-шлюз, редактор через
ACP, сервис - каждый пользователь решает сам. Сообщение при установке говорит, что юнит на месте и не
включён; **`coddy serve install`**, запущенный от имени пользователя, для которого предназначен
сервис, включает и запускает его (см.
[руководство по сервису](../operate/serve.md#как-пользовательский-сервис-systemd-в-linux)).

### Первый запуск

```bash
mkdir -p ~/.coddy
cp /usr/share/doc/coddy/config.example.yaml ~/.coddy/config.yaml
# set a provider key in ~/.coddy/config.yaml
coddy
```

Можно обойтись без копирования - запустите **`coddy`** и наберите **`/login`**. Команда входит в
NeuralDeep (или **`/login codex`**, **`devin`**, **`opencode`**) и записывает провайдера и его модели в
**`~/.coddy/config.yaml`** ([Консоль](../surfaces/console.md#вход-в-аккаунт-провайдера-login)).

### Обновление и удаление

Обновляйтесь через пакетный менеджер или дайте Coddy скачать пакет релиза за вас от root - оба пути
приводят к одному результату, а **`coddy update`** от обычного пользователя сообщит об этом вместо
того, чтобы молча заменить файл из пакета (см. [update.md](update.md#установки-которыми-владеет-пакетный-менеджер)).

```bash
sudo apt-get install ./coddy_<newer>_linux_amd64.deb   # or dnf install ./...rpm
sudo coddy update -y                                   # downloads and installs the package
coddy serve install                                    # if you run the service: restart it on the new binary
```

Работающий сервис держит бинарник, с которым запустился, до перезапуска, а перезапуск и выполняет
последняя строка; обновление печатает такое же напоминание.

```bash
coddy serve uninstall        # first, as each user that enabled the service
sudo apt-get remove coddy    # or: sudo dnf remove coddy
rm -rf ~/.coddy ~/Coddy      # only if you also want the sessions, config and workspace gone
```

Удаление пакета не может добраться до **`~/.config`** каждой учётной записи, поэтому включённый
сервис остаётся включённым, а удаление печатает команды, которые его убирают
([Удаление сервиса](../operate/serve.md#удаление-сервиса)).

После подключения репозитория пакетный менеджер сможет устанавливать новые релизы Coddy при обновлении.

### Самостоятельная сборка пакетов

```bash
make deb
make rpm
```

См. [build.md](../contributing/build.md#пакеты-дистрибутивов).

## macOS (Homebrew)

```bash
brew install coddy-project/coddy-agent/coddy
```

Cask лежит в собственном тапе Coddy, [coddy-project/homebrew-coddy-agent](https://github.com/coddy-project/homebrew-coddy-agent),
и каждый релиз его обновляет. Команда добавляет тап, доверяет этому одному cask и ставит бинарник
**`coddy`** из архива для macOS последнего релиза, а также **`man coddy`** и автодополнения bash и zsh.
Нужна macOS 13 или новее - минимальная версия, которую записывает бинарник, собранный тулчейном Go 1.27. На macOS 14
или новее `coddy desktop` открывает нативное окно Cocoa/WKWebView без установленного браузера, на
более старых версиях - браузер семейства Chromium. **`tmux`** cask не ставит. Его caveats, которые выводятся после установки
и командой **`brew info --cask coddy`**, рекомендуют **`brew install tmux`** для консольной сессии,
которая переживает терминал. Ещё они дают две строки для **`~/.zshrc`**, с которыми zsh загружает
автодополнение. zsh из поставки macOS не запускает **`compinit`**, и без него Tab не дополняет
**`coddy`** ([Homebrew](homebrew.md#установка-сейчас)).

Обновления приходят вместе с релизами.

```bash
brew upgrade --cask coddy
```

Homebrew 7 ничего не загружает из стороннего тапа, пока ему не доверяют. При установке по полному
имени Homebrew начинает доверять этому cask, поэтому следующие команды принимают короткое имя
**`coddy`**. Чтобы доверять всему тапу, один раз выполните **`brew trust coddy-project/coddy-agent`**, после
этого по имени работает и **`brew install --cask coddy`**. Удаление идёт через Homebrew.

```bash
brew uninstall --cask coddy      # brew zap --cask coddy also removes ~/.coddy
```

Homebrew ставит атрибут карантина на каждую загрузку cask, а бинарник Coddy не нотаризован. Поэтому
после установки cask снимает этот атрибут с **`coddy`**, и macOS пропускает первый запуск. Если macOS
всё же остановит первый запуск, снимите атрибут сами командой
**`xattr -d com.apple.quarantine "$(which coddy)"`**.

Команда, которую эта страница давала раньше,
**`brew install --cask https://github.com/coddy-project/coddy-agent/releases/latest/download/coddy.rb`**,
больше не работает. Текущий Homebrew не принимает cask по URL или по пути к файлу и отвечает
**`No Cask with this name exists`**. Как перевести на тап Coddy, установленный таким способом,
описано в разделе [Устранение неполадок](troubleshooting.md#brew-сообщает-no-cask-with-this-name-exists).

На Mac, где тап ещё не добавлен, **`brew install coddy`** работает, только если Coddy попадёт в
один из собственных репозиториев Homebrew, и этот вопрос ещё открыт. Открытые консольные программы Homebrew направляет в
**homebrew/core** как формулу, которая собирается из исходников, поэтому тап служит нашим
собственным каналом распространения и в Homebrew не подаётся. Весь путь, включая то, что
сейчас его блокирует, описан в [homebrew.md](homebrew.md).

**`coddy update`** распознаёт установку через Homebrew и отсылает к **`brew upgrade`** вместо того,
чтобы заменять файл, который отслеживает Homebrew, - **`brew upgrade --cask coddy`** для этого cask
и **`brew upgrade coddy`** для формулы. Homebrew отказывается работать под **`sudo`**, так что
привилегированного обходного пути здесь нет.

## Android (Termux)

```bash
pkg install curl
curl -fsSL https://coddy.dev/install.sh | bash
```

В Termux скрипт скачивает сборку для Android - **`coddy_X.Y.Z_android_arm64.tar.gz`** на
64-битном ARM-устройстве и **`coddy_X.Y.Z_android_amd64.tar.gz`** на x86_64. Архив для Linux там
не запускается. Termux, нацеленный на Android 10 и новее, запускает каждую программу через
компоновщик Android, а тот отвергает статический исполняемый файл с ошибкой
**`has unexpected e_type: 2`**. В остальном установка такая же, как в Linux - **`~/.local/bin`**,
man-страница и автодополнения в **`~/.local/share`** и блок в **`~/.bashrc`**. То, что на
устройстве отличается (программы, которые запускает Coddy, сертификаты, работа **`coddy serve`** в
фоне), описано на отдельной странице [Android (Termux)](android.md).

## FreeBSD

```sh
pkg install -y bash curl
curl -fsSL https://coddy.dev/install.sh | bash
```

Скрипт скачивает **`coddy_X.Y.Z_freebsd_amd64.tar.gz`** или
**`coddy_X.Y.Z_freebsd_arm64.tar.gz`** и ставит его так же, как в Linux: в **`~/.local/bin`**,
man-страницу и автодополнения в **`~/.local/share`**, а блок - в rc-файл вашей login-оболочки, для
стандартного **`sh`** во FreeBSD это **`~/.profile`**. Бинарник слинкован статически, рядом с ним
порты не нужны, а **`bash`** и **`curl`** нужны самому скрипту.

Systemd во FreeBSD нет, поэтому **`coddy serve install`** там недоступен. Чем его заменить, включая
путь через **`rc.d`**, и чем интерфейсы ядра BSD отличаются от Linux, описано на отдельной
странице [FreeBSD](freebsd.md).

## После установки

```bash
export PATH="$HOME/.local/bin:$PATH"
coddy -v
# edit ~/.coddy/config.yaml, or run coddy and type /login
coddy serve            # in this terminal
coddy serve --daemon   # in the background, restarted if it dies
coddy serve install    # Linux: as a systemd user service
```

В Linux с systemd **`coddy serve install`** вместо этого запускает Coddy как пользовательский сервис
вашей учётной записи. Команда включает юнит, который установил пакет, или записывает свой для
бинарника, который поставил скрипт установки, и запускает сервис с рабочей папкой **`~/Coddy`**.
**`coddy serve uninstall`** снова убирает его. Про лог, работу после выхода из системы и удаление
читайте в [руководстве по сервису](../operate/serve.md#как-пользовательский-сервис-systemd-в-linux). Там, где
systemd нет, используйте **`coddy serve --daemon`**.

## Windows

### Куда ставится Coddy

| Что | Путь |
|------|------|
| Бинарник | `%LOCALAPPDATA%\Programs\coddy\coddy.exe` |
| Конфигурация | `%USERPROFILE%\.coddy\config.yaml` |
| Сессии и память | `%USERPROFILE%\.coddy\sessions\` |

Каталог пользователя берётся из **`$env:USERPROFILE`** (`%USERPROFILE%`), `$HOME` для этого **не** подходит, потому что в Windows PowerShell и Git Bash на `$HOME` нельзя полагаться (в Git Bash `$HOME` может отличаться от `%USERPROFILE%`).

### PATH в текущей сессии

`install.ps1` добавляет каталог бинарника в **пользовательский** `PATH`. Новые терминалы подхватывают его автоматически, а терминал, из которого вы устанавливали, **нет**. Откройте новый терминал или обновите переменную на месте.

```powershell
$env:Path = [Environment]::GetEnvironmentVariable("Path","User") + ";" + [Environment]::GetEnvironmentVariable("Path","Machine")
```

(Если у вас есть Chocolatey, подойдёт и `refreshenv`.)

### Интеграции с редакторами и агентами - указывайте абсолютный путь

Некоторые харнесы запускают **`coddy acp`** через `cmd /c` или `sh -c` и не наследуют пользовательский `PATH`. Чтобы не ловить ошибки подключения вида "command not found", указывайте в клиентах абсолютный путь.

```text
%LOCALAPPDATA%\Programs\coddy\coddy.exe
```

### Работа без открытого терминала

После настройки провайдера зарегистрируйте Coddy как сервис Windows:

```powershell
coddy serve install
coddy serve status
coddy serve restart
```

Сервис запускает `coddy serve` без окна консоли и продолжает работать после закрытия PowerShell. Управляйте им командами `coddy serve status`, `stop`, `restart` и `uninstall`. Для регистрации и удаления требуется PowerShell с повышенными правами. Сервис работает от имени виртуальной учётной записи `NT SERVICE\Coddy` с ограниченными правами, а не LocalSystem. При установке Coddy выдаёт ей доступ к бинарнику, выбранному домашнему каталогу и конфигурации, а также к рабочей папке сервиса `workspace` внутри домашнего каталога. SCM перезапускает сервис после сбоя и после изменения конфигурации, которому нужен новый процесс.

### Пакетные менеджеры

Манифесты Scoop и winget пока не опубликованы, работа над ними отслеживается в [issue #42](https://github.com/coddy-project/coddy-agent/issues/42). До тех пор используйте `install.ps1` выше и обновляйтесь командой `coddy update -y`.

## Docker

```bash
docker compose pull && docker compose up -d
```

См. [Docker](docker.md).

## Обновление

```bash
coddy update -y
```

См. [update.md](update.md).

## Сборка из исходников

См. [build.md](../contributing/build.md) и раздел README **Other installation methods**.

<!-- docsgen:source sha256=ce346bfdf6885a07 -->

<!-- docsgen:source sha256=87761449bf006950 -->

<!-- docsgen:source sha256=93a02681d34fe400 -->

<!-- docsgen:source sha256=ac92d1b091b25afc -->

<!-- docsgen:source sha256=ffaeb40f52b02263 -->

<!-- docsgen:source sha256=b568efac8719b597 -->

<!-- docsgen:source sha256=340aec3cc8dac4fc -->

<!-- docsgen:source sha256=6c3d1c2f5647a1ae -->

<!-- docsgen:source sha256=1be07ba24af6b911 -->

<!-- docsgen:source sha256=be1c8efad4f76236 -->

<!-- docsgen:source sha256=5cb6815968978394 -->

<!-- docsgen:source sha256=3474e570cc2bad03 -->

<!-- docsgen:source sha256=76a21ffb7886876a -->

<!-- docsgen:source sha256=2d5571f3f9e27ca0 -->

<!-- docsgen:source sha256=25f39ba8815a5da8 -->

<!-- docsgen:source sha256=cb3e398440ed6920 -->

<!-- docsgen:source sha256=862081ea0f10f89d -->

<!-- docsgen:source sha256=02d590ecd8299c21 -->

<!-- docsgen:source sha256=4722486717c932d7 -->

<!-- docsgen:source sha256=9908787c63592f37 -->

<!-- docsgen:source sha256=94f4640b533f7feb -->

<!-- docsgen:source sha256=ffccdb453a1bb7ce -->

<!-- docsgen:source sha256=9bcaf48b36ea393c -->

<!-- docsgen:source sha256=f7c4bea6eea60ee4 -->

<!-- docsgen:source sha256=9e43aa98fdef939e -->

<!-- docsgen:source sha256=75f4826102ddd2ac -->

<!-- docsgen:source sha256=bc38fc87444ed637 -->

<!-- docsgen:source sha256=55a98876a999011f -->

<!-- docsgen:source sha256=31aaca1324429f06 -->

<!-- docsgen:source sha256=f382dbd29a59d773 -->

<!-- docsgen:source sha256=fffd83f40cf767c1 -->

<!-- docsgen:source sha256=3474e570cc2bad03 -->

<!-- docsgen:source sha256=a779ae8910d6929e -->

<!-- docsgen:source sha256=31f83b094b869ce1 -->

<!-- docsgen:source sha256=7b692302539bec18 -->

<!-- docsgen:source sha256=5617edd1b16ce20e -->

<!-- docsgen:source sha256=c5a9dda111abc480 -->

<!-- docsgen:source sha256=30901785675b47ea -->

<!-- docsgen:source sha256=df2e98f2a2a7cd75 -->

<!-- docsgen:source sha256=e04c3d0fca28f452 -->

<!-- docsgen:source sha256=c7e396a194b2ee4c -->

<!-- docsgen:source sha256=005b62665742eccd -->
