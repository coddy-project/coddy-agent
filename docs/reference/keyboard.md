# Keyboard

The keys of the console TUI and of the web UI composer, as the code binds them: the console table comes from `external/cli/app.go` and `external/cli/tui/editor.go`, the web UI table from `external/ui/src/ui/chat/Composer.tsx` and the components it opens. The console prints its own short version with `/hotkeys`.

## Console

With a next-prompt suggestion in the empty editor, **Tab** or **Right** copies it into the draft (`agent.prompt_suggestions`, enabled by default). The same keys accept the hint in the web composer.

Keys are parsed into the `ctrl+x` / `shift+enter` / `alt+backspace` notation of `external/cli/tui/keys.go`. While a modal is open, only the modal sees the keyboard; while the suggestion menu of the editor is open, it takes the navigation keys first.

| Key | Action |
|---|---|
| enter | send when idle; during a turn queue in `agent.queue_mode` (first use asks for the default) |
| shift+enter / ctrl+j | newline (a backslash right before enter also splits the line, for terminals that do not report shift+enter) |
| escape | close the suggestion menu if open; otherwise stop a running `!!` command; otherwise stop a `/login` sign-in that waits for the browser; otherwise interrupt the running turn (`HandleSessionCancel`) |
| ctrl+c | clear the editor; on an empty editor, twice within 2 s exits |
| ctrl+d | exit when the editor is empty |
| ctrl+g | restore the native console layout and turn off extension mouse reporting |
| F6 | switch focus between the panel and prompt in `/extensions chat` mode |
| ctrl+l | model selector |
| F1 | the built-in documentation ([Built-in documentation](../features/built-in-docs.md#the-console-help)); `/docs` where the terminal keeps F1 for itself |
| ctrl+p / ctrl+shift+p | cycle the configured models forward / backward |
| shift+tab | cycle the reasoning level (models with `reasoning_levels`) |
| ctrl+o | expand the header hints, the last tool output (a live draft while `write` / `edit` / `apply_patch` arguments still stream) and the last `!!` block |
| ctrl+t | collapse or expand thinking blocks |
| up / down | prompt history on the first / last line of the draft; cursor movement otherwise |
| ctrl+v / alt+v | paste the picture the clipboard holds as an `[image #N]` marker; with an X display it opens in the markup window first ([Pasting and marking up pictures](../features/picture-markup.md)) |
| tab | during a turn with a draft and no suggestion menu open, queue in the mode opposite to Enter; otherwise open completion or insert a tab |
| 1 / 2 | only while the first-use queue question is on the status line: save Steer / After turn as the Enter mode and queue the message; escape puts the draft back |
| `/` at the start of the draft, `@` anywhere | open the command menu and the mention menu as you type ([Mentions](../features/mentions.md#in-the-console)) |
| tab / enter | mention menu open: take the highlighted row; a folder or `@session:` keeps the menu open on what it holds |
| escape | mention menu open: close it |

Inside the `/tasks` overlay ([Background tasks](../features/background-tasks.md#in-the-console)):

| Key | Action |
|---|---|
| up / down | move between the tasks |
| enter | open the task under the cursor: its command and the last lines of its output |
| s | stop the task under the cursor, or the open one, if it is still running |
| r | read the tasks, and the open task's output, again |
| escape | leave the open task; on the list, close the overlay |

Inside the help that F1 and `/docs` open ([Built-in documentation](../features/built-in-docs.md#the-console-help)):

| Key | Action |
|---|---|
| letters, backspace / shift+backspace | edit the search (in the list) |
| up / down | move between the entries; on a page, scroll a line |
| enter | open the entry at its section; on a page, scroll a line |
| pgup / pgdn / space | scroll a page by a screen |
| home / end | the top / the bottom of the page |
| tab / shift+tab | the next / the previous section of the page |
| n / p | the next / the previous page of the documentation |
| / | from a page, back to the search |
| escape | leave the page; on the list, close the help |
| F1 / ctrl+c | close the help |

Editing keys inside the draft:

| Key | Action |
|---|---|
| left / ctrl+b, right / ctrl+f | one character |
| alt+left / ctrl+left / alt+b, alt+right / ctrl+right / alt+f | one word |
| home / ctrl+a, end / ctrl+e | start / end of the line |
| backspace / shift+backspace, delete | one character back / forward |
| ctrl+w / alt+backspace | delete the word before the cursor |
| alt+d / alt+delete | delete the word after the cursor |
| ctrl+u, ctrl+k | delete to the start / end of the line |

Menus, selectors and prompts:

| Key | Where | Action |
|---|---|---|
| up / down | suggestion menu, every selector | move the highlight |
| enter / tab | suggestion menu | apply the highlighted row; enter on a slash command applies and submits in one stroke, so `/resume` + enter opens the picker directly |
| escape | suggestion menu | close it |
| typed characters, backspace / shift+backspace | model, mode, theme and resume selectors | filter the list |
| enter | selector, permission prompt, question | choose the highlighted option (a permission prompt offers the options the agent sent) |
| escape / ctrl+c | selector, permission prompt, question | cancel; a cancelled permission prompt rejects the call |
| space | question with `multiple: true` | toggle the highlighted option |
| escape | custom answer editor of a question | back to the option list |

The markup window a pasted picture opens in on an X display ([Pasting and marking up pictures](../features/picture-markup.md#the-markup-window)):

| Key | Action |
|---|---|
| p / o / r / a / t / c | pick the pencil, ellipse, rectangle, arrow, text or crop tool |
| enter | Done: attach the picture as marked up; while a label is typed, finish the label |
| escape | Cancel: attach nothing; while a label is typed, drop the label |
| backspace | while a label is typed, delete its last character |
| ctrl+z | drop the label being typed, else take back the last step |

Platform notes from the code: a lone Escape is resolved after 10 ms locally and 100 ms when `SSH_CONNECTION` or `SSH_TTY` is set (`external/cli/tui/terminal.go`); an Escape followed straight away by `/` waits for neither, and is never read as alt+`/` - the console takes the Escape and then the slash command, so a selector is closed and the next command typed in one movement; the backslash-and-enter newline exists for terminals that do not report shift+enter; `ctrl+c` on a non-empty editor clears it, so the exit needs an empty editor and a second press; a character a terminal reports as an encoded key while Shift is held (xterm's modifyOtherKeys, which the console turns on, and Kitty's key reports) is typed as text rather than read as a shortcut, so typing does not stop at the first letter of a capitalised word.

## Web UI

The composer is a plain `textarea`; keys not listed here keep their browser meaning.

| Key | Where | Action |
|---|---|---|
| `/` | [Prompt history](../surfaces/web-ui.md#prompt-history), outside text fields | focus the search field |
| Enter | composer, any device with a keyboard, a narrow window included | send when idle; while a turn runs, queue text and attachments in the configured `agent.queue_mode` (first use asks which mode to prefer) |
| Tab | composer while a turn runs, with a draft and no picker open | queue text and attachments in the mode opposite to the Enter preference |
| Shift+Enter | composer | newline (browser default, not intercepted) |
| Ctrl+Enter / Alt+Enter | composer | newline at the caret, replacing a selection (browsers insert none, so the composer does) |
| Cmd+Enter | composer | send, like Enter |
| Enter | composer, touch-only device (no hovering pointer, a coarse one: a phone) | newline; sending is the button, since a phone keyboard has no Shift+Enter |
| Enter, Tab, arrows, Escape, Ctrl+Z | composer, while an input method is composing (the keydown carries `isComposing`, or in Safari keyCode 229 within 100 ms of `compositionend`) | belong to the input method: nothing is sent, no slash, `@`, command option or line-range picker takes a row, moves its highlight or closes, and Ctrl+Z does not bring back the draft from before Improve prompt; any other keyCode 229, which Android keyboards send for ordinary keys, works the pickers as an ordinary key, though an Enter with it still does not send |
| Alt+↑ / Alt+↓ (macOS: Option+↑ / Option+↓) | chat transcript or empty composer | jump to the previous / next [prompt](../surfaces/web-ui.md#prompt-history) without copying it |
| ArrowUp / ArrowDown | empty chat composer or the end of a recalled message | [recall an earlier message](../surfaces/web-ui.md#prompt-history) / move to a newer one, then back to an empty field |
| ArrowUp / ArrowDown | slash, `@` or command option menu open | move the highlighted row, wrapping at both ends |
| Tab | slash menu open | apply the highlighted command |
| Tab | `@` mention menu open | apply the highlighted row, also while a turn runs |
| Tab | command option menu open (`/compact --model`, `/goal -r`) | put the highlighted option, model or reasoning level into the draft |
| Enter | slash, `@` or command option menu open | apply, without sending; a folder or a scheme row keeps the `@` menu open, and `--model` opens the list of models |
| Escape | slash, `@`, command option or line-range picker open | close the picker; the `@path:N-M` picker stays closed for that mention until the draft moves on |
| Escape | context breakdown popover open | close it |
| Escape | composer expanded over the chat | fold it back to the height of its text; the next Escape leaves an edit when one is open ([Web UI](../surfaces/web-ui.md#long-prompts-in-the-composer)) |
| Ctrl+Z / Cmd+Z | composer, right after Improve prompt | restore the draft from before the improvement, once |
| Enter / Space | context ring button focused | open or close the breakdown |
| Escape | environment menu | close it, wherever the focus is |
| Escape | folder browser (Open folder…) | close the new-folder dialog, clear and collapse the filter, then close the browser. Each press takes one step, skipping the closed dialog or collapsed filter. Escape has no effect while the creation request is pending |
| / | folder browser (Open folder…) open, new-folder dialog closed, cursor not in a text field | show and focus the folder filter ([Filtering folders](../surfaces/web-ui.md#per-session-workspace-folder--branch--worktree)) |
| Escape | Skills install search in Settings, with a query typed | clear it and take the marketplace results away; the next Escape is the drawer's |
| / | History open, outside a text field or select | focus the History search field |
| / | Settings, outside a text field or a select | put the cursor in the settings search and show its results; on a narrow screen with a section open, go back to the tiles first; a `/` badge in the empty field shows the key while the field is not focused, on every width, and a touch-only device has none ([Web UI](../surfaces/web-ui.md#settings-search)) |
| ArrowUp / ArrowDown, Enter | settings search with results | move the highlighted result, open it |
| Escape | settings search | with results showing, clear the query; in the field with them hidden, clear the query; the next Escape belongs to the drawer |
| Escape | a screen the rail opened: History, Scheduler, Swarm over a chat, Docs, Settings | close it as its × does, back to what was under it; one step at a time: an open job of the scheduler or its runs, an open row of Settings and a Settings section on a phone or tablet go back first, and an open menu, picker, tip or combobox list, or a search with text in it, takes the key before the screen ([Web UI](../surfaces/web-ui.md#layout)) |
| Enter | question prompt | send the answer, once every question has one; typed in the composer it still belongs to the composer |
| Escape | question prompt | skip the questions, unless a screen of the rail is open over the chat or a picker of the composer took the key |
| Escape / Tab | confirmation dialog | cancel / keep the focus inside the dialog |
| Ctrl+Shift+F / Cmd+Shift+F | an open chat, composer included | open the Files window, or close it ([Web UI](../surfaces/web-ui.md#workspace-files)) |
| Escape | Files window | clear the filter when it has text, else close the window; the dock under it stays for the next Escape |
| Escape | edits window | put the ⋮ menu away when it is open, clear the tree's filter when it has text, else close the window; with the discard question open, answer that instead and leave the window ([Web UI](../surfaces/web-ui.md#the-edits-window)) |
| P / O / R / A / T / C | markup editor, outside a label | pick the pencil, ellipse, rectangle, arrow, text or crop tool ([Pasting and marking up pictures](../features/picture-markup.md#in-the-web-ui)) |
| Enter / Escape | markup editor | Done / Cancel; in a label, finish it / drop it |
| Ctrl+Z / Cmd+Z | markup editor | drop the label being typed, else take back the last step |
| F1 | anywhere | open the documentation reader, or close it ([Built-in documentation](../features/built-in-docs.md#the-web-ui-reader)) |
| / | documentation reader, outside a field | put the cursor in its search box |
| ArrowUp / ArrowDown, Enter, Escape | documentation search box | move the selected hit, open it at its section, clear the search; in an empty box Escape closes the reader |

Stopping a turn has no key: it is the Stop button in the composer bar. The `@` menu opens as you type an `@` ([Mentions](../features/mentions.md#in-the-web-ui)), and a `:` after a file turns it into the line-range picker; neither is a binding.

### Canvas board

On the [Canvas](../features/canvas.md), board shortcuts leave text fields alone. The table also lists shortcuts for editing cards, labels and URLs.

| Key | Where | Action |
|---|---|---|
| `+` / `=` or `-` | board itself focused | zoom in or out |
| `0` | board itself focused | fit the board in view |
| F | board, where the browser supports full screen | toggle full screen |
| Space + drag | board, including Draw | pan |
| Shift+click | board item | add the item to the selection or remove it from the selection |
| Ctrl+F / Cmd+F | board outside Draw | search nodes and edges |
| Shift+1 / Shift+2 | board outside Draw | fit the board / fit the selection |
| Arrow keys | board outside Draw and presentation, nothing selected | pan the board by 32 CSS pixels per keypress |
| Arrow keys | board outside Draw and presentation, editable nodes selected | move the selection by one board pixel per keypress, whatever the zoom; a group carries every node inside it, and the repeats of a held key are one undoable edit on release |
| Shift+Arrow keys | board outside Draw and presentation, one node selected | select the nearest visible text card or file in that direction |
| Arrow keys | read-only board outside Draw and presentation, one node selected | select the nearest visible text card or file in that direction |
| ArrowRight / ArrowDown / ArrowUp / PageDown; ArrowLeft / PageUp | presentation | next / previous slide |
| Escape | search, focus or presentation | leave the active view |
| Shift+F10 / Context Menu | board | open the board or selection menu |
| Delete / Backspace | board with a selection | remove the selected items |
| Ctrl+Z / Cmd+Z | board, outside Draw | undo the last available board edit |
| Alt + drag (macOS) / Ctrl + drag (Windows and Linux) | drag a board node | duplicate |
| Ctrl + drag (macOS) / Alt + drag (Windows and Linux) | drag a board node | move without snapping to the grid |
| Ctrl+Enter / Cmd+Enter | editing a card | save the card |
| Enter | editing a single-line label or URL | save the value |
| Escape | editing a card, label or URL | cancel the edit |
| V / P / O / R / A / T / E | Draw | select Move, Pen, Ellipse, Rectangle, Arrow, Text or Eraser |
| Ctrl+Z / Cmd+Z | Draw | undo the last drawing change, or a text edit while typing a label |
| Escape | Draw | cancel the current gesture or leave Draw; confirm before discarding unsaved changes |

### Composer and workspace pickers

Mode, Model, Reasoning, Service tier, Permissions, Toolset, and the folder and branch pickers expose the current selection to assistive technology. Use the keys below while the chip or its picker has focus. There is no global shortcut for these pickers.

| Key | Where | Action |
|---|---|---|
| Enter / Space | picker chip | open the picker and focus the first option in a menu without a filter; focus the existing filter in the folder and branch pickers and in Model when there are more than five backends |
| ArrowUp / ArrowDown | filter or options | move between options |
| Home / End | options | move to the first or last option |
| Enter | option | select it and close the picker |
| Enter | model filter | select the first match |
| Tab | menu without a filter | close the menu and continue in the page's tab order |
| Tab | picker with a filter | reach separate actions such as Open folder…, Create branch… or Commit history, when present; individual options are not Tab stops |
| Escape | open picker | close it without changing the selection |

Escape and selection return focus to the chip. If `/model`, `/reasoning`, `/effort`, `/permissions` or `/toolset` opened the picker, focus returns to the message field instead. Open folder…, Create branch… and Commit history move focus straight into their dialogs. Closing a dialog returns focus to the folder or branch chip that opened the picker.
