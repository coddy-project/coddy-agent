# Updating Coddy

Use **`coddy update`** to download official release binaries from [GitHub Releases](https://github.com/coddy-project/coddy-agent/releases) and replace the **`coddy`** executable you are running.

On Windows, Coddy starts a short-lived helper from the system temporary directory. If the executable belongs to the Coddy Windows service, the helper stops that service before replacing the file and starts it again after the update. Service-aware updates require an elevated PowerShell because they control SCM. A service that was stopped before the update remains stopped. If the new build cannot start, the helper restores the previous executable and service state. Without a registered service, the helper waits for `coddy update` to exit, keeps a backup of the installed executable and replaces it. The helper does not start Coddy afterwards: the console opens only when you run `coddy` yourself. The helper's status lines continue in the same `cmd.exe` or PowerShell console after the `update` command returns, so `coddy update` reports success once the download is staged, not once the swap has happened.

Every download is checked against the `SHA256SUMS` asset the release publishes before anything is unpacked or installed, and that list against its signature, `SHA256SUMS.minisig`, by a public key the binary carries, so whoever can upload release assets cannot upload a matching list too. A release from 1.3.68 on that misses either file, whose signature does not verify or that is signed for another tag is refused. An older release without them is reported and installed anyway, and so is a release of a fork named with `--repo`, which has keys of its own. The signature is minisign's, so `minisign -Vm SHA256SUMS -P <public key>` checks it by hand.

## Release checks and update surfaces

Coddy checks GitHub Releases when the console or a server starts and then once every 24 hours. The result is cached in `$CODDY_HOME/update-release.json` for 24 hours, so several surfaces do not repeat the same request. `coddy update --check` remains the manual shell check.

Automatic checks are on by default. To stop them, for example on an air-gapped host, set this in `config.yaml`.

```yaml
update:
  check: false
```

With `check: false` Coddy makes no automatic release requests. Manual checks and installs you start yourself still work. The cache records release information only. Before installing through an interactive surface, Coddy fetches the latest stable release again and checks that its version matches the one you confirmed. Installation requires a valid signature on the checksum list.

Every surface names the installation route before anything is written: archive replacement, the Windows helper, a system package, Homebrew, a container image, a development build or a manual installation. A route Coddy cannot perform shows the command to run instead. Docker and Kubernetes installations are never updated in place, because a replaced binary inside a container is lost when the container is recreated.

![The shared release check, the install step and the separately confirmed restart](../assets/diagrams/update-flow.png)

*The shared release check, the install step and the separately confirmed restart*

### Console

When a newer release is known, the console hints `update X.Y.Z available, /update`. `/update` shows the current and latest versions, the release notes and the installation route, and asks for confirmation before installing. The console does not exit or restart itself. After a local install, exit and start `coddy` again by hand.

In remote mode `/update` updates the local console. `/update server` updates the attached server, including a node reached through a swarm relay. Confirm installation and restart separately. Before restarting, the console shows how many sessions will pause and how many background tasks will stop. Resume each session by hand.

### Web UI and server

The web UI shows **Update available** in the navigation rail and an update control in **Settings** next to the version. The dialog shows the current and latest versions, the installation route and the release notes. **Update** installs the release with progress. After installation on Unix, the dialog offers **Restart now**, with the same warning about paused sessions and stopped background tasks. After the restart the page reconnects, reads the server version and reports either the new version or why it did not change.

For an archive update on Unix, Coddy keeps the previous server executable. Once you confirm restart, the replacement has 45 seconds to verify its version, read the configuration, check the required modules and bind the configured TCP ports without accepting traffic. If validation fails, Coddy tries to restore the previous executable. The replacement then has another 45 seconds after acquiring the runtime lock to report startup readiness. Only then does Coddy discard the backup. On startup error or timeout, Coddy restores the executable and restarts the previous version once shutdown completes. The guard cannot recover from a forced kill, a failure before acquiring the lock or a later outage of an external service. Use the package manager to roll back a system package.

On Windows, exit Coddy and let the helper finish replacing the file before starting Coddy manually. Registered services follow the rules above.

The update actions have the same rights as the web UI itself. On a server without a password, anyone who can open the web UI can update and restart it; on a server with a password, the signed-in user can. There is no separate administrator role for updates.

The built-in `http_request` tool can read update status but refuses a `POST` to `/coddy/update` or `/coddy/update/restart`, including relay mounts and redirects that preserve the method. This restriction does not cover shell commands or other HTTP clients.

Telegram has its own administrator-only `/update` flow, described with the [Telegram gateway](../surfaces/gateway.md).

## What gets installed

CI publishes one archive per platform on each SemVer tag **`X.Y.Z`**, plus Linux distribution packages:

| Archive | Platform |
|---------|----------|
| **`coddy_X.Y.Z_linux_amd64.tar.gz`** | Linux x86_64 |
| **`coddy_X.Y.Z_linux_arm64.tar.gz`** | Linux arm64 |
| **`coddy_X.Y.Z_android_arm64.tar.gz`** | Android arm64, under Termux ([Android](android.md)) |
| **`coddy_X.Y.Z_android_amd64.tar.gz`** | Android x86_64, under Termux |
| **`coddy_X.Y.Z_freebsd_amd64.tar.gz`** | FreeBSD x86_64 ([FreeBSD](freebsd.md)) |
| **`coddy_X.Y.Z_freebsd_arm64.tar.gz`** | FreeBSD arm64 |
| **`coddy_X.Y.Z_windows_amd64.zip`** | Windows x86_64 (**`coddy.exe`**) |
| **`coddy_X.Y.Z_darwin_amd64.tar.gz`** | macOS Intel |
| **`coddy_X.Y.Z_darwin_arm64.tar.gz`** | macOS Apple Silicon |
| **`coddy_X.Y.Z_linux_amd64.deb`** | Debian, Ubuntu and derivatives, x86_64 |
| **`coddy_X.Y.Z_linux_arm64.deb`** | Debian, Ubuntu and derivatives, arm64 |
| **`coddy_X.Y.Z_linux_amd64.rpm`** | Fedora, RHEL, openSUSE and derivatives, x86_64 |
| **`coddy_X.Y.Z_linux_arm64.rpm`** | Fedora, RHEL, openSUSE and derivatives, arm64 |

The Linux, FreeBSD, Android and macOS archives carry the man page and the bash and zsh completions beside the binary; the packages install the same files where the system expects them - see [Install](install.md#linux-packages-deb-rpm). Every release also publishes **`coddy.rb`**, the Homebrew cask for the two macOS archives of that tag, and commits the same file to the tap [coddy-project/homebrew-coddy-agent](https://github.com/coddy-project/homebrew-coddy-agent), which is where **`brew install coddy-project/coddy-agent/coddy`** and **`brew upgrade`** read it.

Each binary is built with the whole tag set - **`http`**, **`ui`**, **`scheduler`**, **`memory`**, **`cli`**, **`gateway`**, **`swarm`**, **`metrics`**, **`browser`**, **`desktop`** and **`computeruse`** - the same as **`make build TAGS="http ui scheduler memory cli gateway swarm metrics browser desktop computeruse"`** and the default Docker image. See [Build from source](../contributing/build.md#release-binaries-ci) for the release pipeline.

## Which file is replaced

**`coddy update`** resolves the running executable (symlinks followed) and overwrites that path. On Android, where Termux may start Coddy through the system linker, that is the binary the linker was given rather than the linker itself. Examples:

- After **`make install`** as a regular user, that is usually **`~/.local/bin/coddy`**.
- When you run **`./build/coddy update`**, it updates **`build/coddy`** in the repo.

This differs from **`make install`**, which always copies to **`~/.local/bin`** or **`/usr/local/bin`**. To update the binary on **`PATH`**, invoke the same **`coddy`** that **`which coddy`** prints.

## The man page and the completions beside it

The Linux, FreeBSD, Android and macOS archives carry **`coddy.1`**, **`coddy.bash`** and **`coddy.zsh`** beside the binary, and the install script puts them into the **`share`** directory of the binary's prefix (**`~/.local/bin`** -> **`~/.local/share`**, **`/usr/local/bin`** -> **`/usr/local/share`**; see [Install](install.md)). **`coddy update`** refreshes every one of those files it finds there, right after the executable, so **`man coddy`** and Tab completion describe the release that is running. A completer left at the previous release keeps offering commands the binary no longer has - that is how a completer went on listing **`http`** and **`gateway`** without **`serve`** after the binary had moved on ([issue #188](https://github.com/coddy-project/coddy-agent/issues/188)).

Nothing is created: a file that was never installed (**`--no-shell-setup`**, a binary copied by hand) is left alone, and an executable outside a **`bin`** directory - a build tree, a bare download - has no **`share`** directory to pair with. A release from before the archives carried those files leaves the installed copies as they are and says so. A file it cannot write is reported after the binary is installed, and the command exits non-zero.

## A server that is already running

**`coddy update`** replaces the file on disk. A **`coddy serve`** that is already running keeps the
binary it started with until it restarts: the systemd user service restarts with
**`coddy serve install`** (it also points a unit it wrote at a binary that moved, see
[the service guide](../operate/serve.md#as-a-systemd-user-service-on-linux)), and a daemon with
**`coddy serve restart`**. A package upgrade prints the same reminder.

## Installations owned by a package manager

A **`coddy`** that **`apt`** or **`dnf`** put on disk is listed in the package database, file by file. Overwriting **`/usr/bin/coddy`** in place would leave that database describing a build that is gone, the next **`apt upgrade`** or **`dnf reinstall`** would quietly put the old version back, and **`dpkg --verify`** would report a checksum mismatch nobody asked for. So **`coddy update`** does not replace a packaged executable. It asks **`dpkg-query -S`** and **`rpm -qf`** who owns the file it is about to write and takes one of two other routes:

- **as an ordinary user** - it changes nothing, names the package that owns the installation, and prints the command that upgrades it (**`sudo apt-get install --only-upgrade coddy`**, **`sudo dnf upgrade coddy`**, ...). The exit code is **1**, so a script notices;
- **as root** - it downloads the **`.deb`** or **`.rpm`** for this architecture, verifies it against the signed **`SHA256SUMS`** like any other asset, and hands it to the package manager it found (**`apt-get`**, **`apt`**, **`dnf`**, **`yum`**, **`zypper`**, else **`dpkg`** or **`rpm`**). The package database stays correct.

**Homebrew** is recognised too, on macOS and on Linux: an executable that resolves into a **`Caskroom`** or **`Cellar`** directory belongs to brew. There is no privileged route there - Homebrew refuses to run under **`sudo`** - so both root and an ordinary user are pointed at **`brew upgrade`**. Which of the two markers matched decides the flag: a **`Caskroom`** path is a cask and takes **`brew upgrade --cask coddy`**, a **`Cellar`** path is a formula and takes **`brew upgrade coddy`**. The distinction is not cosmetic - **`--cask`** on a formula install fails, there being no cask by that name to upgrade.

```bash
sudo coddy update -y
```

Ownership is asked of the package database, not guessed from the path, so a binary you copied out of **`/usr/bin`** keeps updating itself, a distribution's own rebuild of Coddy is recognised like ours, and a build under **`~/.local/bin`** is untouched by any of this.

A release published before this pipeline has archives but no packages. Root is told exactly that and pointed back at the package manager, rather than being handed an archive that would overwrite the packaged file.

**FreeBSD** has no such check, because there is no FreeBSD package or port of Coddy to own a file: **`coddy update`** replaces whatever executable it is running as. Install it into your own prefix - which is what the install script does - rather than over something **`pkg`** put in **`/usr/local/bin`**. See [FreeBSD](freebsd.md).

## Commands

Check for a newer release (exit **0** if up to date, **1** if a newer **`X.Y.Z`** exists):

```bash
coddy -v
coddy update --check
```

Install the latest release (prompt **`[y/N]`** unless **`-y`**):

```bash
coddy update
coddy update -y
```

Install a specific tag:

```bash
coddy update --version 0.9.3
coddy update --version 0.9.3 -y
```

Override the GitHub repository (default **`coddy-project/coddy-agent`**):

```bash
coddy update --repo coddy-project/coddy-agent
```

`--no-restart`, which scripts written for earlier releases pass, is still accepted and has no effect.

Install without the report of what changed (see [What changed](#what-changed)), for a script that only wants the install lines:

```bash
coddy update -y --no-notes
CODDY_UPDATE_NOTES=0 coddy update -y
```

All flags:

```bash
coddy update --help
```

## What changed

![The report after an update: every skipped release with its notes and the comparison link](../assets/update-report-dark-1920.png)

*The report after an update: every skipped release with its notes and the comparison link*

Once the update is in, **`coddy update`** says what it brought. It lists every release between the version that was running and the one it installed, oldest first, each with the day it was published and its release notes, and ends with the GitHub comparison for the whole range ([issue #195](https://github.com/coddy-project/coddy-agent/issues/195)):

```console
Installed 1.0.37 (/home/user/.local/bin/coddy)

Changes since 1.0.35:
1.0.36 (2026-09-11)
  - fix(update): refresh the man page and the shell completions beside the binary (#193)
1.0.37 (2026-09-11)
  - feat(config): --dry-run probes what config.yaml points at before anything starts (#194)
Full changelog: https://github.com/coddy-project/coddy-agent/compare/1.0.35...1.0.37
```

The notes are the release bodies GitHub holds, trimmed for a terminal: the generated *What's Changed* heading, the author trailer and the *Full Changelog* footer of each release go, the pull request number stays as **`(#N)`**, and a hand-written body keeps its sections as plain titles. The report is capped at 20 lines, so a long gap ends in **`... N more lines`** and the comparison link, which covers every release at once.

The report is printed on every route that installs something - the archive, the Windows helper handoff, and the **`.deb`** / **`.rpm`** route as root - and never on **`--check`** or when Coddy is already up to date. A build with no release to count from (**`coddy -v`** prints **`dev`**), and a **`--version`** that walks backwards, get the notes of the release just installed and the link to its page instead of a range.

Fetching the list is a second request to the GitHub API, bounded to 15 seconds, and it cannot fail the update: offline, rate-limited or answered with anything but a list, the report shrinks to the **`Full changelog:`** line alone. **`--no-notes`** skips it entirely, and so does **`CODDY_UPDATE_NOTES=0`** (also **`false`**, **`no`** or **`off`**) in the environment, for scripts and CI steps that only want the install lines.

## Version comparison

**`coddy -v`** may show a git describe string (for example **`0.9.2-5-gb6b7d31-dirty`**). **`coddy update`** compares the leading **`X.Y.Z`** prefix to the release tag. A local **`dev`** build is treated as older than any published SemVer release.

## Other upgrade paths

| Method | When to use |
|--------|-------------|
| **`coddy update`** | You already have a release binary on disk and want the next (or a specific) GitHub release. |
| **`make install`** | You built from a clone and want **`build/coddy`** on **`PATH`**. |
| **`make build TAGS="..."`** | You need custom tags or local changes not in releases. |
| **Docker** | **`docker compose pull`** / image tag **`X.Y.Z`** on [GHCR](https://github.com/coddy-project/coddy-agent/pkgs/container/coddy-agent). |
| **`go install ...@latest`** | Quick install without release assets; default module tags only (no **`http`** / UI unless you build from source). |
| **`apt` / `dnf` / `zypper`** | You installed the **`.deb`** or **`.rpm`**; install the newer package file, or run **`sudo coddy update`** to have it fetched for you. |
| **`brew upgrade --cask coddy`** | You installed the Homebrew cask (the executable resolves into a **`Caskroom`**). |
| **`brew upgrade coddy`** | You installed a Homebrew formula (the executable resolves into a **`Cellar`**). |

## Limitations

- Only platforms listed in the release table are supported; others get a clear error.
- On Windows, Coddy waits up to 30 seconds for another process to release the executable. A permission failure reports much sooner and names the directory: installing into `Program Files` needs an elevated console. If the update cannot be installed, the current executable is left in place; if the updated binary cannot be started, Coddy restores the backup.
- The Windows helper deletes itself through the Coddy it just installed. Installing a release older than that handoff - `coddy update --version` walking backwards - leaves the helper in `%TEMP%` until the next `coddy update` sweeps it.
- Asset downloads resume after a temporary connection failure (up to three attempts). GitHub supports the HTTP range requests Coddy uses to resume; a server that does not support ranges is downloaded again from the beginning, and one that resumes at the wrong offset fails the download rather than installing a spliced archive.
- **`coddy update`** needs outbound HTTPS to **`api.github.com`** and the asset CDN (GitHub release downloads).
- The package route is Linux-only (Homebrew installs are reported, never upgraded by Coddy), and the package manager runs non-interactively, so an upgrade that would remove another package fails instead of asking. Run the package manager yourself in that case.
- Config under **`$CODDY_HOME`** is not modified; only the binary, or the package that carries it, is replaced.
