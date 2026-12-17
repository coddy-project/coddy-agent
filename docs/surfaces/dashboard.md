# Session dashboard

Open **Dashboard** in the sidebar or go to `#/dashboard`. The window over
your chat shows which conversations need your attention and which tasks are
still running. By default, the list refreshes every 10 seconds while the tab is visible.

![The session dashboard with four columns](../assets/dashboard/dashboard-board-dark-1280.png)
*Chats on the current server grouped by status.*

**Provider limits** is collapsed by default. Open it to load quotas. Click the refresh icon next to the heading to fetch them again. If the cards do not fit, scroll sideways to see the other providers.

![Provider limits on the dashboard](../assets/dashboard/dashboard-limits-dark-1280.png)
*Each bar shows the share of the quota used for that period.*

## The columns

- **Working** - the chat is running a turn. If the turn ends while a subagent or background command is still running, the card shows **Background**. It stays in **Working** until the parent resumes if the result triggers a new turn;
- **Waiting for you** - a question or permission request needs your answer. The chat moves here even if its turn is still open;
- **Failed** - the last non-cancelled turn failed and nothing is running in the chat;
- **Finished** - other chats updated within the last `dashboard.idle_window_hours` hours (24 by default).

Pinned chats come first in each group. Both pinned and unpinned chats show the most recently updated first. The browser tab shows the card counts in group order, for example `1/2/0/4`.

![The dashboard in the light theme](../assets/dashboard/dashboard-board-light-1280.png)
*The bar on the left marks an unread finished chat.*

## The cards

Click a card to open its chat. Hover over a truncated title to read it in full. The working directory comes first, followed by the current Git branch if there is one. The model, time worked and last update appear below. A checklist with open items shows its progress. The background task count matches the chat header.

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

## Settings

Open **Settings** > **Dashboard**, make your changes and save them.

![Session dashboard settings](../assets/dashboard/dashboard-settings-dark-1280.png)
*The dashboard and its provider limits have separate switches.*

- `dashboard.enable` - turn off the board to hide it from navigation. The direct link offers to open Settings. The HTTP API remains available;
- `dashboard.show_provider_limits` - hide the provider limits section without disabling the board. When hidden, the board makes no usage requests;
- `dashboard.refresh_interval_seconds` - refresh the session list every 5 to 3600 seconds. The default is 10 seconds. This does not refresh provider limits;
- `dashboard.idle_window_hours` - keep finished chats visible for up to 8760 hours (one year). The default is 24 hours.

Set either number to `0` to use its default. Both switches are on by default.

## On a phone

![Dashboard at 390 pixels wide](../assets/dashboard/dashboard-board-dark-390.png)
*Swipe sideways between columns and scroll vertically through the cards in each column.*

On phones and tablets, open **More** (three dots) and select **Dashboard**. From 600 to 959 pixels wide, groups stack vertically with two cards per row.
