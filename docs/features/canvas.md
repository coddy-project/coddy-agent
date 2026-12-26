# Canvas

A canvas is a `.canvas` file of the workspace, in JSON Canvas, the format of Obsidian's canvases, opened in the Files window of the web UI like any other file. Its tab shows a board: the HTML pages the file names run on it as live frames, and its cards, groups and edges are drawn as Obsidian draws them. You click through the pages, point at an element and say what to change in the chat composer over the board, and the agent reads what the browser saw. Since the board is the file, it is in git, a board drawn in Obsidian opens in Coddy and a board made in Coddy opens in Obsidian.

Ask in your own words:

```text
Sketch a landing page for the shop and put it on the canvas, phone and desktop.
```

The agent writes the page with the file tools, in a folder of its own, and calls `canvas_show`. With no canvas in the chat yet it makes one, `canvas/<folder of the page>.canvas`, and the Files window opens on it at the new frame; on a phone the chat stays, and the tool's card opens the file.

![A .canvas file in the Files window: two frames of the same page, at desktop and phone size, the board controls](../assets/canvas/canvas-board-dark-1280.png)

*One page at two sizes: each frame runs the page's own files.*

To return to the current board, send `/canvas` on its own in the chat. The command opens the board without asking the agent or adding a frame. If the chat has no board, you get a notice instead of a new board. Extra words or attachments turn the command into a regular message.

`/canvas` shows the board even if you normally view `.canvas` files as JSON. It leaves your saved preview setting unchanged.

![The slash menu offering the canvas command](../assets/canvas/canvas-session-dark-1280.png)

*Select `/canvas` from the suggestions, then press Enter.*

## Putting a page on the canvas

A frame is an HTML page of the session's workspace (`.html` or `.htm`, outside dot-named folders, at most 10 MB; data inlined past that belongs in files of its folder), and a file node of the `.canvas` file. It is put there two ways:

- the agent calls `canvas_show` with its path, and with `file` to name the canvas;
- you pick **Open on canvas** in the **More** menu of the Files window, for an HTML file.

A page shown without a file goes on the chat's canvas: the `.canvas` file a page was last shown on or the one you opened last in the Files window. A chat that has none gets a new `canvas/<folder>.canvas`, numbered when the name is taken. The canvas_show card in the transcript opens the file on the frame it put there.

| Size | Width × height |
|---|---|
| `desktop` (default) | 1280 × 800 |
| `tablet` | 820 × 1180 |
| `phone` | 390 × 844 |
| custom | 320-3840 × 320-4320, `width` and `height` together |

The same page at the same size is one frame: showing it again focuses that frame. Showing it at another size adds a second frame, which is how one page is checked at three widths at once. A canvas runs at most 24 pages; a node past that is drawn as a card. The address of a canvas is the Files window's, `#/s/<session>/files?path=<file>.canvas`.

A frame loads the files under its **root**, by default the page's folder. A page in the workspace's top folder has the whole workspace as its root and can read every file of it outside dot-named folders, so the tool warns about it: keep a page in a folder of its own.

## Working on the board

The switch at the board's top left says what a click does:

- **Interact** - clicks, keys and the wheel over a page go to the page;
- **Comment** - a click on an element of a page picks it;
- **Draw** (editable boards only) - strokes go over the board.

The wheel over the board zooms it at the pointer, the way the picture viewer and the swarm map zoom: a turn of the same length doubles or halves what is under the pointer. Dragging the empty board pans it, two fingers pinch it. The zoom controls at the board's top right are the same as theirs: minus, the level (the percentage, or the fit glyph while the board is fitted; a click fits everything), plus; with the board focused, `+`, `-` and `0` do the same. A pan or a zoom moves the board as one layer and draws nothing on it again, so a board of many pages stays as smooth as an empty one. A frame's title bar moves it, and its buttons change its size, reload it and take it off the canvas (the files stay).

A picked element opens a note beside it. **Add** inserts a marker into the board draft. You can add several elements before pressing **Message Coddy**; the button's counter shows how many are marked. The composer opens over the board, with each marker in the text. Remove a marker with its ×, Backspace or Delete. Hover anywhere on the marker or focus its × with the keyboard to highlight the element when its page is available.

Write between the markers to give each element context. On send, Coddy expands the markers in order into the page, size, CSS selector, HTML snippet when present, and note, interleaved with your text. The markers are part of the draft, not links. The board uses the chat's own composer, including mode, model, files and the [message queue](message-queue.md). While the window covers the chat, permission and question cards appear above the button when the composer is minimized and above the composer when it is open.

Minimize the composer to return to the board. **Continue writing** reopens any non-empty draft without marked elements, including one with files or a sketch; marked elements instead keep **Message Coddy** and its counter. The board draft is separate from the chat draft and kept per file until the web interface page is reloaded; reloading a frame does not clear it. If a send is refused, its text, files and markers return to the board draft. **Chat** is a separate button that closes Files and returns to the conversation.

![The board composer with marked elements on a wide screen](../assets/canvas/canvas-compose-dark-1280.png)

*The chat composer over the board, with marked elements in the draft.*

![The board composer on a phone](../assets/canvas/canvas-compose-dark-390.png)

*The same composer on a phone.*

![Comment mode: a heading of the page picked, with a note for the agent](../assets/canvas/canvas-comment-dark-1280.png)

*A picked element and its note. Add puts a marker in the draft.*

A frame reloads itself when a file under its root changes, and only that frame: the board is read again after every tool call, on every change the server announces and every 4 seconds while it is open, a frame whose files moved loads again, and a read that changed nothing draws nothing. Escape closes the note first, then leaves Comment, then closes the window. **Preview** in the window's **More** menu switches the tab to the file's JSON and back.

On a phone the Files window takes the screen below the top bar, the board takes the file's place, and the frames start fitted.

![A .canvas file on a phone: the frames fitted, a picked element](../assets/canvas/canvas-board-dark-390.png)

*On a phone: the same board, fitted to the screen.*

## Finding and presenting nodes

Click the magnifier to search. Board shortcuts work outside Draw mode when the board has focus. Press `Ctrl+F` (`Cmd+F` on Mac) to open search. Search covers card text, file names, loaded notes, links, frame titles and edge labels. Choose a result to fit the matching node or edge in the window. A match inside a collapsed group reveals its contents for you without changing the file.

![Search on a board with a collapsed group](../assets/canvas/canvas-search-dark-1280.png)

*Select the search result to see the card inside Archive.*

Click a node and press Shift with an arrow key to move to the nearest visible text card or file in that direction; in a read-only view a plain arrow key does the same. With nothing selected the arrow keys pan the board by 32 CSS pixels per keypress, in Interact as in Comment. With editable nodes selected they move the selection by one board pixel per keypress, whatever the zoom; a group carries every node inside it, and the repeats of a held key become one undoable edit on release. Shift-click to select several nodes. `Shift+2` fits the selection and `Shift+1` fits the board. Right-click or long-press a node for **Focus**, **Select connected edges** and **Copy link**. The link opens the board at `&node=<id>` and requires access to the chat.

In a card or a Markdown note on the board, `[[design/process.canvas#review]]` links to the node `review`. Add `!` before the brackets to show a preview. Embedded pages never run. A second embed inside the preview becomes a link.

Use **Set as start slide** to save the first slide in `metadata.startNode`. Choose **Present** to follow outgoing edges from there, or from the selection if no start slide is set. At a fork, the presentation follows unvisited edges in label order, with unlabelled edges last. Use **Back** to retrace your steps and **End** to stop. Search, focus and the slide history stay out of the file.

![Presentation controls below the current slide](../assets/canvas/canvas-present-dark-390.png)

*The controls show the current slide, the next edge and its destination.*

**Export board** and **Export selection** download an SVG or PNG. Frames and embedded previews appear as placeholders. Coddy removes credentials, query strings and fragments only from the addresses of link nodes, not from ordinary text. Check the text of your cards before sharing the file. PNG files fit within 8192 pixels per side and 16 million pixels in total.

## Organizing a board

Use **Collapse group** to save a group as a label bar. Only nodes strictly inside the group disappear. Click the bar to peek inside, or choose **Expand group** to save it open. A hidden page unloads and loses its local state. Zooming out can also unload small pages. Fit the board or selection to bring them back.

Use the node menu to group a selection or flip the selection's layout. **Swap positions and sizes** exchanges the positions and sizes of two nodes. If either node is a group, **Swap positions** keeps both sizes so the group still contains its members. **Move to new board** creates a sibling `.canvas` file and replaces the selection with a file node. Edges to the rest of the board connect to that node. The move cannot be undone. The new board does not inherit page approvals or wider file access.

Use **Reverse edge direction** to swap the ends of an edge. **Color and line** changes shapes, borders, alignment, line patterns and arrowheads. Coddy reads Advanced Canvas styles and stacking order. The first edit that needs the plugin format upgrades legacy collapse and start flags to version `1.0-1.0`. Undo keeps this upgrade. Open a legacy board with portals in Obsidian first.

## Editing cards and edges

Double-click an empty spot to add a card. Double-click a card to edit its Markdown, or an edge to edit its label. Click outside to save or press Escape to cancel. If someone else changed the card, your draft stays open. Use **Copy** to take the draft elsewhere or **Keep mine** to replace the current text. A shortened preview cannot be edited in place.

![Editing the Markdown source of a card on the board](../assets/canvas/canvas-source-editor-dark-1280.png)

*Edit Markdown directly on the card. Press Escape to cancel.*

Use the board menu to add a file, an HTTP or HTTPS link or a group. Drag from a side handle to another node to connect them. **Add connected card** makes a card and an edge together. **Duplicate** copies a group with its contents, except live pages. **Read-only view** turns off editing in this view only. It does not change anyone's permissions.

On a Markdown note, **Pull outgoing links** adds notes it links to. **Pull backlinks** finds notes that link to it. Try a note containing `[Design](design.md)` and `[[Roadmap|Next steps]]`. Coddy adds up to 30 new notes per request, reuses existing cards and skips duplicate edges. It scans at most 5,000 Markdown files or 50 MB, skipping hidden paths, symbolic links and notes excluded by `.gitignore` or `.git/info/exclude`. Check the list of skipped links if a note is missing.

## Drawing and asking for changes

Choose **Draw** and mark a card or sketch in an empty spot. **Move** moves marks, not the cards underneath. The **Eraser** removes a whole shape. The **Undo last action** arrow undoes one stroke, move or erasure. `Ctrl`+`Z` (`Cmd`+`Z` on Mac) does the same, even with a Russian keyboard layout. While you type a label, the shortcut undoes your last text edit instead. If you click **Exit** with unsaved changes, choose **Stay** to continue drawing or **Exit without saving** to discard them.

![A pen mark on the checkout card](../assets/canvas/canvas-draw-draft-dark-1280.png)

*The mark becomes a separate drawing. The text underneath stays intact.*

**Done** saves the sketch as a new SVG in `sketches/` next to the board. Double-click a stroke to edit it. Each save uses a new file, so an older SVG stays on disk. A sketch can contain up to 5,000 shapes and span up to 20,000 board units on each axis. The request must fit in 1 MiB and the SVG in 4,000,000 bytes. Split a large sketch into smaller drawings if it exceeds either limit.

Select **Ask Coddy** on a saved sketch, or **Send** while drawing. The composer opens at once with the sketch as a separate attachment; remove it with its ×. Add your request in the composer. For example, try "Turn this sketch into a Mermaid diagram beside it" or "Apply these marks to the existing cards". If you don’t specify a result, the agent can ask which one you want. Plan and Ask modes answer in chat without editing the board.

The message identifies the sketch and includes excerpts from the cards and edges it marks. A model that reads images also gets a PNG preview up to 2,000 pixels on each side when the browser can draw it. A live page appears as a placeholder. The message does not include the SVG source.

![How a sketch reaches the agent and a checked edit returns to the board](../assets/diagrams/canvas-edit.png)

*The browser saves the sketch before asking for a change. The server checks the board version before applying the agent's edits.*

Outside Draw, `Ctrl`+`Z` or `Cmd`+`Z` undoes a board edit, including a batch made with `canvas_edit`. Undo leaves sketch files on disk and does not restore removed pages. The server keeps a limited history in memory. An expired undo key, a restart or a conflicting change can prevent undo.

## What the agent sees

The browser that shows a frame reports on it: whether it loaded, its title, the errors and warnings of its console and the exceptions nobody caught. `canvas_inspect` reads those reports, so the agent finds a broken script without asking you to open a console. After an edit it passes `wait_seconds` and gets the report for the new files, or says that none came. The console lines are the page's own output and are handed to the model as untrusted data, never as instructions. Reports exist only while someone has the canvas open; they are kept in memory, 20 lines per frame.

| Tool | Arguments | What it does |
|---|---|---|
| `canvas_show` | `path`, `file`, `title`, `device`, `width`, `height`, `root`, `frame` | Puts a page on the `.canvas` file `file` (made when missing), or on the chat's canvas, or points the frame `frame` at it; with a `.canvas` file as `path`, makes that file the chat's canvas |
| `canvas_edit` | `file`, `ops` | Applies a batch of node and edge changes in one write. Agent mode only. See the [tool reference](../reference/tools.md) for permissions |
| `canvas_inspect` | `file`, `frame`, `wait_seconds` | Reads the browser's reports of one frame or all of them, waiting up to 15 seconds for one on the current files |

A subagent working in the chat's folder shows its pages on the chat's canvas, so three variants of a page from three subagents are compared side by side. A subagent in a [worktree](worktrees.md) of its own is refused: its pages are not files of the folder the chat's canvas is in.

## Obsidian canvases

Obsidian keeps a canvas as a `.canvas` file in [JSON Canvas 1.0](https://jsoncanvas.org): nodes of four kinds - text, file, link and group - placed on a plane, and edges between them. Every canvas of Coddy is such a file, so a `.canvas` file of the workspace opens in the Files window as its board, and opening it makes it the chat's canvas: the pages the agent shows next go on it.

![An Obsidian canvas in the Files window: a group with a text card, a note and a link, an edge with a label into a live frame of the shop page](../assets/canvas/canvas-obsidian-dark-1280.png)

*A board drawn in Obsidian: its page runs as a frame, its cards, group and edges are drawn as they are.*

What the board shows of the file:

- a file node naming an HTML page of the workspace is a live frame, at the node's size;
- a text card is its Markdown, rendered as in Obsidian, where a single line break is a line break;
- a file node of a `.md` note shows the note, rendered the same way and read again every 10 seconds while the board is open, a picture shows the picture, any other file is a card with **Open in Files**;
- a link node is a card that opens the address in a new tab (only an `http` or `https` one);
- a group is a frame under the nodes, with its label;
- an edge is a curve from side to side, with its arrows, its label and its colour; colours are the six presets of JSON Canvas or a hex value.

What the canvas writes back to the file:

- a frame shown, moved, resized or taken off the canvas; a new frame becomes a file node right of everything on the board, a removed one takes its edges along;
- a card, a link or a group dragged on the board; a group carries the nodes inside it;
- new and edited cards, files, links, groups and edges, including file nodes for saved SVG sketches.

Coddy keeps unknown keys and formats the JSON as Obsidian does. Opening or reading a board does not change the file.

Obsidian makes edits of its own as it draws a canvas: a picture node takes the picture's proportions, and an edge without sides gets the sides it is drawn with. They show in the file after Obsidian's next save, not after Coddy's.

`canvas_show` writes the file without a permission prompt: the node of the frame it shows and nothing else, or a new file with that one node under `canvas/`.

A frame's settings that JSON Canvas has no field for - a device its size does not say, a title - go under a `coddy` key of its node, which Obsidian keeps. A node Coddy did not move keeps its own numbers, even one smaller than a frame may be. A root wider than the page's folder, the generation behind a frame's address and which file is the chat's canvas stay with the session and never reach the file, so a `.canvas` file that arrives with a checkout cannot widen what its pages may read: a page reads its own folder unless `canvas_show` widened it in this chat. Its pages do not run until you let them, see [Pages that came with the checkout](#pages-that-came-with-the-checkout). Two chats with the same file open take turns writing it, and each writes only what it changed.

Edits in Obsidian appear on the open board within seconds. The agent should use `canvas_edit` rather than rewriting the JSON with file tools.

Paths in a node are relative to the workspace, so the workspace is the Obsidian vault, or the file names its pages from the vault's root. The file must be a regular file of the workspace outside dot-named folders, at most 8 MB; one that does not parse says so on the board and is never written. A node whose id is not letters, digits, `-` and `_` (at most 64) is drawn as a card and does not run.

## Pages that came with the checkout

A `.canvas` file is a file of the repository, and so are the pages it names: a board that came with a clone or a pull would otherwise run a page that reads the workspace and sends it out. A page Coddy put on a board runs: one the agent showed with `canvas_show`, or one you put there with **Open on canvas**. Every other page of a board waits for you. Its frame stands empty, names the page and the folder it would read, and loads nothing.

![A board that came with the workspace: its page waits in an empty frame with the button that runs the board's pages](../assets/canvas/canvas-held-dark-1280.png)

*A page that came with the checkout loads nothing until you let it run.*

**Run the pages of this board** on a waiting frame opens a dialog that lists every waiting page with the folder it reads. **Run pages** lets exactly those pages run. If the board's pages changed while the dialog was open, nothing runs and the dialog shows the new list. The closed-lock icon beside **Chat** at the bottom of the board, **Hold pages**, takes the decision back: every page of the board waits again, the ones Coddy put there included, and the addresses handed out before stop working.

![The dialog before the pages of a board run: the page and the folder it reads](../assets/canvas/canvas-trust-dark-1280.png)

*The dialog names each page and the folder it may read and send out.*

The decision is about which pages run, not about what they hold or what else the board draws. Moving a card, adding a note or editing a page keeps it. A page the file names later, one that a branch or a pull added, waits on its own while the others run. A page Coddy puts on a waiting board runs, and the board's other pages keep waiting. `canvas_show` and `canvas_inspect` tell the agent which pages wait.

Decisions are kept in `${CODDY_HOME}/canvas-trust.json`, per project: a linked git worktree shares what its main checkout decided, and each checkout keeps a record of its own. A board made before this version has no record, so its pages wait once.

`tools.canvas.project_trust` sets the policy.

| Value | Pages that run |
|---|---|
| `ask` (default) | the pages Coddy put on the board and the pages you let run |
| `allow` | every page of every board |
| `deny` | only the pages Coddy put on the board; a waiting page offers no button |

## What a page can do

A frame runs under a sandbox that grants it no origin of its own:

- the frame's address carries its own capability: `/coddy/canvas/<capability>/<page>`, signed by the server for that session, `.canvas` file, frame, root and generation, valid while the file holds the frame at that generation in the session's working directory, and for 12 hours at most;
- the server answers it with `Content-Security-Policy: sandbox allow-scripts allow-forms allow-modals` and the iframe has the same sandbox, so the page runs scripts in an opaque origin: no cookies, no storage of the web UI, no access to its API; `localStorage` and `sessionStorage` work in memory for the life of the frame, and forms post nowhere;
- every API route refuses a request whose `Origin` is `null` with 403, whatever credential it carries, so a page cannot drive the server even where the server has no token; the frame's own file route is the one exception;
- a page loads from its own address, from `data:` and `blob:` addresses, from the common CDNs while `tools.canvas.allow_cdn` is on and from the hosts of `tools.canvas.allowed_sources`; `fetch` and WebSocket reach its own address and the same hosts;
- the page can read every file under its root and send it to any of those sources, or anywhere by navigating its own frame with what it read in the address: what it may read is what you put under its root;
- a page that navigates away from the canvas says so on its frame, and the frame's old address stops working; **Back to the page** loads it again under a new one;
- the frames serve no symbolic links and no dot-named path, and a folder answers its `index.html`, never a listing.

A frame's address works through a [remote server](../surfaces/console.md#remote-mode---remote) and through a [swarm relay](../operate/swarm.md) as it does locally: the relay carries it to the node without the relay's credential, and the capability in the path is all the node checks.

## Configuration

```yaml
tools:
  canvas:
    enable: true          # false hides the tools and the canvas
    allow_cdn: true       # cdn.jsdelivr.net, unpkg.com, cdnjs.cloudflare.com, cdn.tailwindcss.com, Google Fonts
    allowed_sources: []   # more hosts a frame may load from and connect to, as https://host or https://*.host
    project_trust: ask    # pages of a board that came with the checkout: ask, allow or deny
```

A CDN and a host in `allowed_sources` are places a page can send what it reads. The fields are listed in the [configuration reference](../reference/config.md). The routes of the canvas and of the frames are in the [HTTP API reference](../reference/http-api.md#canvas).

The canvas is a surface of the web UI. In the console and in an editor over ACP the tools are offered as well and the `.canvas` files are written, but nothing runs the frames; there the [preview server](preview-server.md) serves a page for a browser of your own.
