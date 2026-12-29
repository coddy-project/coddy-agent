# Desktop window

`coddy desktop` opens Coddy as an application on your own machine: a window with a strip of tabs,
one chat per tab, over the same web interface `coddy serve` serves. It is a verb of the ordinary
binary, which the release builds carry, and it runs on Linux, FreeBSD, macOS and Windows.

![The desktop window with two tabs, a chat in front](../assets/desktop/desktop-tabs-dark-1280.png)

*Two chats as tabs: the one in front is named after its conversation, `+` opens another.*

## What it is

The window holds the web interface you already know. Every tab is that interface, loaded again, so
a chat behind a tab keeps its transcript, its scroll position and its stream of events while you
work in another one. The agent, the sessions and the configuration are the same: the window is a
client of an ordinary HTTP surface, started on a loopback port of this machine.

What the window adds over opening a browser:

- it starts as a program, from a launcher or a terminal, with no address to type;
- you can group chats into windows and restore the main window's tabs on restart;
- it is a window of its own, with no address bar, bookmarks or other tabs around the chat;
- it keeps the agent's session cookie out of the browser you read mail in.

How the parts fit together, from the launch to the chat in the frame:

![How the desktop window works: the launcher, the page in the window and the chats in its frames](../assets/diagrams/desktop-window.png)

*All windows use the same loopback server. Each has a tab strip and one frame per chat.*

## Getting it

Every release binary carries the window, so an installed Coddy already has it:

```bash
coddy desktop
```

From a checkout, `make desktop` is `make build` with the shipped tag set:

```bash
make desktop        # build/coddy with tags: http ui scheduler memory cli gateway swarm metrics browser desktop computeruse
./build/coddy desktop
```

The surface costs 0.44 MiB in a binary that already carries the HTTP server and the web interface,
which is why it is a verb rather than a second program to install and update, and why every build
has it - the release archives, the packages, the Homebrew formula and the container image alike.

macOS release archives include the Cocoa/WKWebView backend.
The native window needs macOS 14 or later for a persistent WebKit store isolated to the agent home,
and a GUI session. On older macOS versions, `auto` falls back to a Chromium-family browser.
Linux, FreeBSD, Windows and macOS builds without the native backend need Chrome, Chromium, Edge,
Brave, Vivaldi or Yandex Browser. Firefox has no application mode.
The native backend needs no C compiler and no Xcode command-line tools: it reaches Cocoa and WebKit
through the Objective-C runtime, so `make build` produces it like any other Go code, and the release
cross-compiles it on Linux. Running a release binary on macOS 14 or later needs neither a compiler
nor an installed browser. See [Building from source](../contributing/build.md#desktop-window-coddy-desktop).

![The native macOS window in Dark at 1280 pixels](../assets/desktop/desktop-native-window-dark-1280.png)

*The macOS native window uses the same tab shell in WKWebView.*

### The Linux package

The `coddy` Linux package includes the application launcher and icon when built with the
`desktop` tag. It replaces the former `coddy-desktop` package. A lean package without that tag
does not install a launcher for a command it cannot run. The package enables nothing, creates no
system account and writes nothing under `/etc`. **Open at login** writes to the invoking user's
autostart folder. A Chromium-family browser is needed for the Linux window.

### Application menu shortcut

On Linux and Windows, the user installer registers a shortcut for the installed binary. For an
existing default user installation, the first interactive desktop or console launch after updating a
release registers it once. On Linux this migration needs a graphical session and does not apply to
system packages or portable binaries; on Windows it applies to the default per-user installation
in an unelevated interactive session. Services and non-interactive commands do not register it.

Deleting a registered user shortcut is respected on later launches and updates. To restore it, run
`coddy desktop --install-shortcut` as that user. This installs or repairs the shortcut and exits
without opening a window. A Linux package also provides its own system-wide menu entry, independent
of the user shortcut.

## Running it

```
coddy desktop [--window auto|browser|native] [--browser PATH] [--frame] [--auth]
              [--config PATH] [--home DIR] [--cwd DIR] [--log-level LEVEL] [-t]
              [--install-shortcut]
```

| Flag | What it does |
| --- | --- |
| `--install-shortcut` | Linux and Windows: install or repair this user's application menu shortcut and exit |
| `--window` | `auto` (the default) tries native when built in, then falls back to the browser when the macOS version or GUI session is unavailable; `browser` uses application mode; `native` uses Cocoa/WKWebView on macOS 14+, which every macOS build carries, release or source; it reports an error if unavailable |
| `--browser` | the browser to open the window with, by name on `PATH` or by path. Also `CODDY_DESKTOP_BROWSER` |
| `--config`, `--home`, `--cwd` | as on `coddy serve`: the configuration file, the agent home, the workspace new chats open in |
| `--frame` | keep a separate system title bar and borders. Without it, on X11 and native macOS, the strip is the title bar; macOS keeps its system buttons |
| `--log-level` | `debug`, `info`, `warn` or `error`, overriding the configuration |
| `--auth` | ask for the credential the configuration carries. Without it the window asks for nothing (below) |
| `-t`, `--test-config` | check the configuration file and exit, starting nothing |

The desktop runs the same site `coddy serve` runs. If a service for the same agent home is already
running, the window connects to that process over a Unix socket or Windows named pipe and starts no second
session manager, scheduler or gateway. The service keeps running when the window closes. This also
works when the public HTTP listener is disabled. If the service predates this connection support,
update its binary and restart it. If Desktop already connects to the service, you can update Desktop
for tab dragging without restarting the service.
On Windows, rerun `coddy serve install` with the same home and config from an elevated shell
as the user who will open the window. This grants that user access to the pipe.

Otherwise the desktop starts the surfaces the configuration enables - the public HTTP surface, the
Telegram and Pachca bots, the swarm relay, the scheduler, the exporter and the browser endpoint -
beside the window's loopback surface. A surface that cannot start stops alone and says so in the
log; the window and the rest keep running. The configuration on disk is not rewritten.

## Tabs

| Action | How |
| --- | --- |
| New tab | `+` after the tabs, or `Ctrl`+`T` |
| Close a tab | its `×`, a middle click on it, or `Ctrl`+`W` for the one in front |
| Switch | click a tab, or `Ctrl`+`1` ... `Ctrl`+`9` |
| Next, previous | `Ctrl`+`Tab` and `Ctrl`+`Shift`+`Tab`, which wrap at both ends |
| Reorder | drag a tab along the strip. The tab follows the pointer once you move it 8 pixels horizontally. When the dragged tab crosses the midpoint of a neighbouring tab, that neighbour shifts aside. Press `Escape` to cancel |
| Move a tab between windows | drag it onto the visible strip of another window in the same Coddy instance and release at the previewed position |
| Move a tab to a new window | drag the tab until the pointer is more than 32 pixels past the top or bottom of the tab or past the left or right edge of the window. Release the mouse button when **Release to move tab to new window** appears |
| Reload the active tab | `Ctrl`+`R` or the reload button in the strip, which reloads that tab and leaves the others alone |
| Copy the active tab address | the link button next to reload copies the live same-origin HTTP(S) URL, preserving its route but omitting `desktop_workspace`, `desktop_workspace_pending` and userinfo, and answers **Link copied** |
| Walk a long row | the two arrows after the empty part of the strip, which appear once the tabs are wider than the bar |

![A tab being dragged along the strip while its neighbour shifts](../assets/desktop/desktop-tab-drag-dark-1280.png)

*A tab follows the pointer while its neighbour moves aside.*

![The strip's page buttons with the "Link copied" answer under them](../assets/desktop/desktop-copy-link-dark-1280.png)

*The page buttons of the strip on X11: reload the active tab, copy its address.*

A middle click on **New chat**, a conversation in **History**, or a rail item such as **Settings**,
**Scheduler**, **Docs** or **Swarm** opens that route in a new tab of this window instead of another
browser window. `Ctrl`+click and `Cmd`+click do the same. A new chat opened this way starts in the
folder of the chat you were reading; before a chat has started, it uses the folder picked on the
start screen. On restart Coddy restores the main window's tabs, including open rail screens.
A new tab shows its start screen immediately while that folder is resolved. If a chat does not
finish loading, the window tries its address again twice before leaving it for `Ctrl`+`R`.

When you restore a tab or move it to another window, an existing chat uses its session's folder
or worktree. Only a new chat or a draft inherits a folder from the tab.

Each window has its own tabs. On X11, drag the empty part of the strip. If the window has a
system title bar, drag that instead. You can put windows side by side, move one to another monitor
or virtual desktop, and detach another tab from any window.
Reloading a detached window keeps its tabs. Coddy does not reopen that window on restart.
On X11 the launcher intercepts browser shortcuts only in the main window. In a detached browser
window use `Alt`+`T`, `Alt`+`W` and `Alt`+`R` for new, close and reload.

Moving a tab reloads its page. Send or clear a draft and save edits first. Drag the pointer onto
the visible strip of another window in the same Coddy instance. You can return the tab to the window
from which you detached it, or move it to any other window in that instance, including the main
window. The strip previews the tab at the drop position. On release the receiving window loads the
page in a hidden frame before confirming the transfer; the tab becomes active after success. The
source keeps its tab until the transfer succeeds. If a transfer fails or the browser blocks a new
window, the tab stays where it was and already open windows are not closed.

When you move the last tab to another open window, the empty window closes. If it was the main
window, Coddy restores the receiving window's tabs on the next launch. If you miss the other strip,
the last tab stays put. Closing a tab with `×` is different: closing the last one opens a new chat.

![Two Coddy windows side by side with separate tab strips](../assets/desktop/desktop-detached-dark-1280.png)

*A new chat on the left and the documentation in a separate window on the right.*

The chords work while you are typing in a chat, and some of them take a detour to get there. A
browser window in application mode answers `Ctrl`+`T`, `Ctrl`+`W`, `Ctrl`+`R` and `Ctrl`+`Tab`
itself - with a new browser window, by closing the application, by reloading the whole strip and by
walking its own tabs - and no page can cancel any of them. On an X11 session the launcher takes
those keys at the X server, with a grab on its own window, and hands them to the tab strip;
`Ctrl`+`Tab` and `Ctrl`+`Shift`+`Tab` are two grabs rather than one, because a grab matches the
modifiers exactly. `Ctrl`+`1` ... `Ctrl`+`9` need none of that, since an application window has no
tabs of its own to switch to and gives the digits to the page. `Alt` stands beside `Ctrl` for every
letter and digit chord, and so does `Cmd`: in the native macOS window `Cmd`+`T`, `Cmd`+`W` and the
`Cmd` digit chords reach the strip. In a browser window a `Cmd` shortcut the browser answers itself
stays the browser's, and `Ctrl` or `Alt` do the same there. `Alt`+`Tab` and
`Cmd`+`Tab` always belong to the window manager and never switch these tabs. A chord is read off the physical
key, so a Russian or any other layout answers the same keys as a US one.

Tabs prefer an equal width of 224 pixels and shrink together to 80 pixels as the row fills (72 pixels when the window is 480 pixels wide or less). Beyond
that, the row scrolls. The active tab is brought into view, and `+` follows the tabs.

A tab follows the conversation header's title, including later changes. While the title loads, the
session list supplies it when available. A chat that has not started yet is `New chat`.

Ahead of the name each tab carries the state of its chat, the same mark the History list uses:

| Mark | What it means |
| --- | --- |
| A filled dot, pulsing | the chat is working: a turn is running, or a background task is still in flight |
| A question mark, named **Permission required** | the chat is waiting for a permission |
| A question mark, named **Question pending** | the chat is waiting for an answer |
| A red dot | the last turn of that chat failed |
| A filled dot in the accent | the chat finished while you were in another tab |
| A hollow ring | the chat is finished |

A turn sent in any tab marks that tab as working immediately; the ordinary session-list poll
then takes over and clears the mark when the work finishes.

Middle-click the only tab to close its window, even when the tray icon is on. If other tabs remain,
a middle click closes just that tab. On the last tab, `×` and `Ctrl`+`W` open a new chat instead.

The main window's strip close button minimises it when **Show the tray icon** is enabled and
the icon is present: the application and the surface behind it keep running, and clicking the icon
or picking **Show the window** brings the window back. With the tray off, or when the icon could
not be shown, the same button closes the main window. On X11 the close button of a detached window
closes that window even when the tray is visible; it does not hide the main window. Detached windows
keep running until you close them. Closing the last window stops the desktop server. **Quit Coddy** in the
tray's menu always ends the application, whichever state the switch is in. Turning **Show the tray
icon** off from the tray's own menu restores a minimised window before removing the icon, so the
restore path is not lost with it.

Each tab is a full instance of the web interface, so memory grows with the number of tabs about as
it would with that many browser tabs. Hidden tabs stay mounted and their response streams continue.
They pause repeated requests for session statistics, background tasks and other screen data, then
refresh the relevant data when you return. The instances share the origin's event channel.

For a local desktop session, each streaming `POST /v1/responses` or composer-stream relay uses its
own WebSocket at `/desktop/stream`, leaving the browser's HTTP connections free for other requests.
The ordinary web interface and remote environments keep their existing transport.

Opening more tabs does not raise the subagent limit. `subagents.max_concurrent` defaults to 10 child
runs across the process; if you intend to run 100 children at once, set it explicitly and size the
host and provider capacity for that workload. The separate per-session background task limit also
applies. See [Subagents](../features/subagents.md) for both limits.

The resource-intensive test below exercises 100 sessions with a stub provider and an explicitly raised
limit. Its result is not a speed guarantee for a real provider or host.

```bash
CODDY_STRESS_100=1 go test -tags=http ./external/httpserver -run '^TestHundredSessionsWithSubagents$' -count=1 -v -timeout=5m
```

## The window itself

On X11 every window uses its tab strip as the title bar by default, including detached windows.
Drag the empty space to move a window, or an edge or corner to resize it. The shared **Show the system
frame** setting is available in every window's menu. On native macOS the main window also uses its
strip as the title bar by default. Detached windows on other platforms and browser windows on macOS,
Windows and Wayland keep the system frame. The strip starts with the desktop menu, reload and copy link, followed by the tabs
and `+`. If the tabs overflow, arrows appear on the right.

On native macOS the red, yellow and green window buttons sit just before the menu in the unified
strip. They move slightly inward as a group without moving the menu. The menu opens directly
below its button. With the strip as the title bar, green
zooms or restores the window without entering full screen. A separate system frame restores
macOS's original full-screen behavior. Dragging the empty strip or its padding moves the window.
AppKit draws the corners and handles resizing at the edges, so the strip draws no extra window
buttons or resize areas. On X11 the strip draws minimise, maximise and close at the right edge, with rounded corners while the window floats and square corners while it fills the
screen.

| Action | How |
| --- | --- |
| Move the window | drag the empty part of the strip; on native macOS its padding also drags |
| Resize the window | drag an edge or a corner; the pointer shows the direction |
| Maximise or restore | double-click the empty part of the strip; on macOS use the green system button, on X11 the middle button at the right |
| Minimise, close | macOS: yellow and red system buttons at the left; X11: the buttons at the right edge |
| The desktop menu | the menu button before the tabs, after the system buttons on native macOS |

In KDE Plasma on X11, drag the empty part of the strip to the left or right edge of the screen.
When KWin shows the outline, release the mouse button to fill that half of the screen. Drag the
strip away from the edge to restore the previous window size.

When you drag an edge or corner of a frameless window, KWin handles the resize. The corners
stay square while you drag and round again after you release the mouse button.

![Moving a tab between two windows in KDE Plasma](../assets/desktop/desktop-tiled-handoff-dark-1280.png)

*The last tab of the left window appears on the right strip before you release the mouse button.*

A window the window manager has pinned - maximised, or tiled against an edge with `Meta`+`Left` -
is let loose when you start dragging the strip, and put back under the pointer, the way dragging a
title bar works everywhere. The keyboard instructions of your desktop apply to this window as they
do to any other.

The first window of a browser profile opens as a landscape rectangle, 1280 by 820, rather than the
tall one a Chromium application window takes by default. After that the browser remembers where you
left it, and Coddy does not override that: a window moved or resized comes back where it was.
The native macOS window starts centred, 1280 pixels wide; it does not save its size or position.

### In the task bar

The window is Coddy's, and the desktop is told so twice over. It carries the
window class `coddy-desktop`, which is what a task bar matches against the
application entries it knows, so an installed Coddy shows its own icon and its
own menu there rather than the browser's - without it the class is derived
from the address the window opens, the task bar finds the browser's entry, and
a right click offers the browser's recent downloads and a new incognito
window. And it carries Coddy's mark as its own icon, at 48 and 128 pixels, for
a machine with no entry installed: a browser gives an application window the
page's favicon at 16 pixels and nothing larger, which a task bar then blurs up
to its own size.

Both are X11. With the browser backend on Wayland, macOS and Windows, the task bar draws what the
browser tells it. The native macOS window belongs to the `coddy` process; this build adds no `.app`
bundle or custom Dock icon.

### Recent folders in the application menu

On Linux and FreeBSD, a desktop launch refreshes the user's application entry,
`~/.local/share/applications/coddy-desktop.desktop` (or under `$XDG_DATA_HOME`), with the running
binary and up to six recent chat folders, newest first. On Linux, a registered shortcut that the
user deleted is not recreated by this refresh. An unregistered portable launch and a FreeBSD launch
create the entry when it is missing. A right click offers the folders; selecting one runs
`coddy desktop --new-chat --cwd <folder>` and hands it to the open window.

A row names the folder and the one above it (`coddy-agent/docs`), because that
is what tells two checkouts of one repository apart; the whole path is in the
command. The folder a row opens also becomes the one the next new chat starts
in, the same as picking it on the start screen.

The strip wears the theme the chats are in. It reads the colours off the chat in front, so all nine
themes of the web interface reach the bar, the tabs and the state dots, and a theme changed in
**Settings** reaches the strip without a reload.

![The same window in the Light theme: the strip, the tabs and their dots in the theme's colours](../assets/desktop/desktop-tabs-light-1280.png)

*The strip in the Light theme, the same window as above.*

## The desktop menu

The button at the left edge of the strip opens the window's own settings. They are the machine's,
not the page's, and live in `<home>/desktop/settings.json`, so they survive a launch that had to
take another port.

![The desktop menu open under the button at the left edge of the strip](../assets/desktop/desktop-menu-dark-1280.png)

*The menu of the window, opened from the left edge of the strip.*

| Entry | What it does |
| --- | --- |
| **New chat** | the same as `+` |
| **Open at login** | Linux and FreeBSD: write `coddy-desktop.desktop` into this user's autostart folder (`$XDG_CONFIG_HOME/autostart`, else `~/.config/autostart`). macOS: a launch agent, `~/Library/LaunchAgents/dev.coddy.desktop.plist`. Windows: a value under this user's `Run` key. Nothing is installed system-wide and nothing needs administrator rights |
| **Show the tray icon** | publishes Coddy's mark in the system tray as a StatusNotifierItem on the session bus. A click on it brings the window back from behind another window or from the taskbar |
| **Start minimised** | the next launch opens the window minimised, which is usually what a window opened at login wants |
| **Show the system frame** | restores the system title bar and borders. On X11 this shared setting is available in every window's menu; the strips stop drawing minimise, maximise and close. Native macOS keeps its system buttons in either mode and restores its original full-screen behavior with a separate frame. Other browser windows keep their system frame |

A switch moves only once the launcher has done the thing: a tray this session has no tray for, or
an autostart folder that cannot be written, leaves the switch where it was and says why on the row.

The tray menu shares **New chat** and the settings with the main window. It adds two actions on
top - **Show the window**, which brings it back from behind another window or from the taskbar, and
**Hide the window**, which puts it away again - and **Quit Coddy** at the bottom, behind a line of
its own. **New chat** in the tray brings the main window back first.

Where a window cannot be driven at all - a Wayland session, where a program may not move or
undecorate a window it does not own - the window keeps the system frame and the strip draws no
buttons of its own. Everything else is the same.

## Links out of Coddy

A link to another site - the documentation, an issue, whatever the model wrote - opens in the
browser you actually use, through your desktop's own opener. Clicked inside a tab it would
otherwise load that site into the frame, where it would sit under a tab strip with no address bar,
no back button and no way out but closing the tab. Coddy's own addresses are not links out and
stay in the window.

Only `http` and `https` are handed over. The window refuses every other scheme, because the opener
passes what it is given to whichever application claims it and a link in a chat is text a model
wrote.

## Notifications

The browser window raises the system notifications the web interface raises. Turn them on in **Settings -
Appearance - Notifications**, and a chat that ends a turn, asks for a permission or asks a question
while no window of Coddy has your attention puts a notice on your desktop; clicking it brings that
chat up. The rules are the web interface's own, described under
[Notifications](web-ui.md#notifications).

What the window adds is that it does not ask. A fresh browser profile is told the answer before its
first window, so turning the switch on does not open the browser's permission bubble over the tab
strip. The grant names this window's address and nothing else, and it holds because the port does.
A launch that had to take another port gets a grant that no longer matches, and the browser asks
once.

WebKit denies notification permission requests made without a user gesture. The native backend
adds no macOS notification bridge. Open the web interface in a browser to use its notification support.

## The port it remembers

The first launch takes a free loopback port and writes it to `<home>/desktop/port`; every later
launch serves on the same one. The port is what a browser scopes a page's stored state to, so
keeping it is what lets the window come back to the tabs you left open, and the first-run tour stay
seen.

Two consequences:

- if something else has taken that port, the launch takes another one and says so. That launch
  starts with no tabs, and the new port is what the next one uses;
- starting the application while a window is already open does not serve a second time. The second
  launch sees the desktop already running and asks it for a window.

Run `coddy desktop` again to open a separate window with a new chat. In the same browser profile,
you can drag a tab onto the other window's strip in either direction. Each window has its own tabs.
Use `coddy desktop --new-chat` to add a tab to the main window instead.

The native macOS window keeps its WebKit store identifier in `<home>/desktop/webkit/id`. WebKit
stores cookies and localStorage in its system-managed data location, separately for each identifier.
The identifier persists across launches, so homes keep separate browser data. The native store and
Chromium profiles are separate; switching backends does not transfer the tab list or sign-in state.

The browser's profile for the window lives in `<home>/desktop/profiles/<browser>`, one per browser.
It is what makes the window a process of its own, and what keeps the agent's cookie out of your
everyday profile. It costs the disk a fresh browser profile costs, a few tens of megabytes.

## Signing in

The window asks for nothing. It binds loopback for the person who started the application, and a
sign-in form in a window they opened themselves proves nothing, so `coddy desktop` serves without a
credential whatever the configuration carries - a bearer token, a sign-in account, both.

**The configuration on disk is untouched.** The same `config.yaml` still signs in the public
surface this process and `coddy serve` run, and the settings screen inside the window shows the
real values, so saving from there does not take the operator's account off disk.

Two things follow. Any program running on this machine can reach that port and drive the agent,
which is the same bargain `coddy serve` makes on loopback by default. And if you want the
credential back - a shared machine, a second user account - `--auth` asks for whatever the
configuration configures, and the sign-in form appears inside the window.

Every other surface the configuration enables runs beside the window, as above, and that too is a
decision of this process rather than an edit: the document stays as written, and the credential the
public surface asks of a visitor from elsewhere is the one it holds.

A remote environment sees the desktop window as a separate browser origin,
`http://127.0.0.1:<port>`, where the port is recorded in `<home>/desktop/port`. On the remote
server, enable `httpserver.cors` and list that exact origin in `httpserver.cors.allowed_origins`.
For a swarm relay, configure `swarm.cors` on the relay instead. The alternative
`allow_loopback: true` admits every loopback page in the browser, not only Coddy's window; use it
only when that broader trust is intended, and protect the remote API with a credential. Starting
the desktop does not change a remote server's CORS policy.

## Linux, FreeBSD, macOS and Windows

The window opens on all four. What differs is how much of it the system lets Coddy drive. FreeBSD
runs the same freedesktop stack as Linux and is driven through the same code, so the two share a
column:

| | Linux, FreeBSD (X11) | Linux, FreeBSD (Wayland) | macOS | Windows |
| --- | --- | --- | --- | --- |
| The window, tabs, settings | yes | yes | native on macOS 14+; browser fallback on older macOS | yes |
| The strip as the title bar | yes | no | native only, with system buttons at the left | no |
| Rounded corners and drag by the strip | yes | no | native only; AppKit draws corners and resize edges | no |
| `Ctrl`+`T`, `Ctrl`+`W`, `Ctrl`+`R`, `Ctrl`+`Tab` taken from the browser | yes | no | no | no |
| `Alt` for the letter and digit chords | yes | yes | yes | yes |
| Tray icon | yes | yes | no | no |
| Open at login | autostart entry | autostart entry | launch agent | `Run` key |

Where a chord cannot be taken from the browser, `Alt`+`T`, `Alt`+`W`, `Alt`+`R` and the digit
chords do the same thing. The strip also accepts `Cmd` when the macOS backend delivers it to the page. `Alt`+`Tab` and `Cmd`+`Tab` stay
with the window manager.

The browser is looked for where each system keeps one: on `PATH` on Linux and FreeBSD, in `/Applications` and
`~/Applications` on macOS, under Program Files and the user's local application data on Windows.
`CODDY_DESKTOP_BROWSER` names one by path for a machine that keeps its browser somewhere else:

```bash
CODDY_DESKTOP_BROWSER="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" coddy desktop
```

The macOS native backend uses Cocoa and WebKit from the system, with a standard file picker for
file inputs and the system browser for HTTP(S) links opened in a new window. The Edit menu supplies
`Cmd`+`C`, `Cmd`+`V`, `Cmd`+`X`, `Cmd`+`A` and `Cmd`+`Z`; `Cmd`+`Q` closes all windows and ends the
run. Downloads from an HTML `download` link or an attachment response go to the standard Downloads
folder. A duplicate name receives a numeric suffix, so an existing file is kept.
Every macOS release archive carries this backend, and no build tag selects it: a macOS build
compiles it. The window needs macOS 14 because its isolated persistent data store uses
`WKWebsiteDataStore.dataStoreForIdentifier`, which is what `auto` asks the class itself for, so
macOS 13 opens a browser instead. `--window browser` asks for the browser on a Mac that has the
native window, and `CODDY_DESKTOP_BROWSER` says which one.
This build adds no tray icon, signing, notarisation or application bundle.

On Windows, `coddy` remains a console program, so the console window it was started from stays
behind the browser window. Browser windows on macOS and Windows keep the system title bar, and
the strip offers no window buttons or frame switch.

If `auto` has no available native backend and finds no Chromium-family browser, it prints the
address and serves until you stop it, so the interface is still reachable in an ordinary browser.

## See also

- [Web UI](web-ui.md) - the interface the window holds
- [coddy serve and the daemon](../operate/serve.md) - the long-running process for everything else
- [Building from source](../contributing/build.md) - build tags and what each one carries
