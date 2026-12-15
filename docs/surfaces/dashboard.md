# Session dashboard

The dashboard answers one question: what is going on right now on this Coddy
server. It shows every chat of the server in five columns, with the usage of
the configured providers above them. It is a screen of the rail at
`#/dashboard`; on a phone it is the first item of the top bar, before History.
The question mark beside the title opens this page.

![The session dashboard with its five columns](../assets/dashboard/dashboard-board-dark-1280.png)
*The board: chats working, in the background, waiting, failed and finished,
with the provider limits above them.*

## The columns

Five columns, in this order: **Working**, **Background**, **Waiting for you**,
**Failed**, **Finished**. The server decides the column of a chat
(`GET /coddy/dashboard`), and a prompt wins over the turn it keeps open:

- **Waiting for you** - a permission request or a question holds the chat;
- **Working** - the chat's own turn runs, even when background tasks run too;
- **Background** - the turn is over, but background work it started is still
  going;
- **Failed** - the last turn failed and nothing runs in the chat now;
- **Finished** - everything else, kept for `dashboard.idle_window_hours`
  (24 hours by default).

A pinned chat leads its column whatever its age, and the rest stay newest
first. An unread finished chat draws an accent bar on its left. The browser tab
shows the counts of the columns (`1/1/1/1/2`), so the board reads from the tab
strip too.

![The same board in the light theme](../assets/dashboard/dashboard-board-light-1280.png)
*The board follows the theme; the unread chat keeps its accent bar.*

## The cards

A card is one chat: its title, model, project folder, the progress of its todo
checklist while that list has an open item, how long the chat's own turns have
run and when it changed last. A pin on the left of the title marks a pinned
chat, and the background-task count is the one of the chat header. A click
opens the chat, the one the board was opened from included.

## The card menu

A right click on a card opens its menu:

![The menu of a card with Stop, Rename, Unpin, Archive and Delete](../assets/dashboard/dashboard-card-menu-dark-1280.png)
*The menu of a running, pinned chat: Stop, Rename, Unpin, Archive and Delete.*

- **Stop** - only while the chat's own turn runs; it ends the turn the way
  Stop in the composer does;
- **Rename** - edits the title in place; Enter saves it, Escape or leaving the
  field discards it;
- **Pin to the top** - keeps the chat first in its column; a pinned chat reads
  **Unpin** and goes back into the order;
- **Archive** - asks first, then moves the chat to History;
- **Delete** - asks first, then deletes the chat and its messages.

## Several chats at once

Ctrl+click (Cmd on a Mac) picks a card or unpicks it; once something is picked,
shift+click selects every card from the last one picked to this one, column
after column. Escape clears the selection first, and the next Escape closes the
board.

![The selection bar over two picked cards](../assets/dashboard/dashboard-selection-dark-1280.png)
*Two picked chats: the bar counts them and offers Archive, Delete and Cancel.*

The bar at the foot of the board counts the picked chats and offers
**Archive**, **Delete** and **Cancel**; archive and delete ask once and then
act on all of them. A chat the server refuses to move stays selected, so you
see what did not go.

## Creating a chat

**New chat** opens the composer of the start screen in a dialog. It keeps its
own model, mode, permission mode, folder and attachments: what you pick there
belongs to the new chat, never to the chat under the board. A send starts the
chat and stays on the board, which reads again as soon as the server takes it.

![The New chat dialog over the board](../assets/dashboard/dashboard-new-chat-dark-1280.png)
*New chat: the start screen's composer in a dialog, with settings of its own.*

## Settings

Both keys live under Dashboard in Settings:

- `dashboard.enable` - whether the web UI shows the board; with `false` the
  rail item is hidden and the screen only points to Settings;
- `dashboard.idle_window_hours` - how long a finished chat stays in Finished,
  24 by default and at most 8760 (one year).

## On a phone

![The dashboard in the stacked layout at 500 px](../assets/dashboard/dashboard-board-dark-500.png)
*The stacked shell: the dashboard is a top-bar item before History, and each
column scrolls its own cards.*

Below 1200 px the rail becomes a top bar and the dashboard is its first item
before History. The five columns keep one row and scroll sideways; each column
scrolls its own cards, so the title, the provider limits and the column
headings stay in place.
