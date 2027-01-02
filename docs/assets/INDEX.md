# Assets index

`docs/assets` holds what the documentation embeds and nothing else: the screenshots and videos the pages show, the brand files the README and the Docker image use. `make docs-check` lists every file here with the pages that reference it and fails on a file nothing references, so an asset is either used or deleted.

## What belongs here

- An image or video that a page under `docs/`, the README, `DESIGN.md` or `CONTRIBUTING.md` embeds, or that the `Dockerfile` copies into the image.
- One folder per feature or page when a page needs more than a couple of images (`subagents/`, `swarm/`, `ui-usage/`, `cli-tui/`, `video/`); one-off images stay at the top level with a descriptive kebab-case name that says what is shown and, for UI captures, the theme and the width: `settings-usage-panel-dark-1280.png`.
- The documentation diagrams in `diagrams/`: one HTML source per diagram on the shared `diagrams/diagram.css` (what each colour means) and `diagrams/diagram.js` (the arrows), and the PNG `make diagrams` renders from it at twice its CSS size, which a page embeds. A source counts as used through its PNG; `make docs-check` reports a picture without its source and a source without its picture. See [Diagrams](../contributing/documentation.md#diagrams).
- PNG for screenshots and diagrams, SVG for logos, MP4 (H.264, no audio, 1280 px wide) for videos. Keep a screenshot under 1 MB and a video under 4 MB; crop to the surface that matters.

Screenshots taken as evidence for a pull request do not belong here. Attach them to the pull request itself (drag and drop in the GitHub editor, which stores them under `user-attachments`), or push them to the orphan `screenshots` branch and link the raw file. Before and after pairs of a fix are pull request material; the documentation keeps only the after state, and only when a page shows it.

## Capture recipes

**Web UI, Full HD tour.** `make build TAGS="http ui scheduler memory cli gateway swarm metrics browser desktop"`, then `coddy serve` on a disposable `CODDY_HOME` at a presentable path (the Skills tab prints the resolved `skills.dirs`) with a small project as the workspace, and Playwright at **1920x1080**, mobile at **390x844**, the original Coddy theme, browser locale `en-US`. The conversations are real turns of a model, not files laid out by hand. The start screen picks its verb at random, so an init script that pins `Math.random` keeps the frame stable. Never capture the provider detail pane of a row that holds a key: it renders `api_key` values in full; the provider list (names only) is safe, and a signed-in row is captured on a made-up credential file, since the masked key is still a piece of a real one. The account usage comes from the provider, so for a frame that shows it `CODDY_NEURALDEEP_BASE_URL` points at a local proxy that answers `GET /v1/limits` with made-up numbers and passes everything else through. The README start screens use Coddy System with Orbit on desktop and Spaceport on mobile.

**Feature captures.** Playwright against `coddy serve` with the SPA embedded, one image per view and state, Dark 1280 wide as the default, Light and 390 wide when the page discusses them. Issue and pull request numbers do not belong in file names; name the surface and the state.

**Console.** A real Konsole window on an isolated Xvfb `:99`, staged by `demo-videos/rig/stage_konsole.sh` and driven with XTEST, 1920 px wide and cropped to the used rows because the TUI renders inline from the top. Deterministic pyte-rendered states live in `cli-tui/`, one `examples/cli/capture_*.py` script per feature. See [Console](../surfaces/console.md), section Captures.

**Videos.** Recorded with the demo rig in `demo-videos/rig` (scripted XTEST takes on Xvfb, post-production with `post.py`: zooms, captions, hotkey badges), then re-encoded for the repository with `ffmpeg -vf scale=1280:-2 -c:v libx264 -preset slow -crf 31 -pix_fmt yuv420p -movflags +faststart -an`. GitHub plays an `.mp4` on its file page, so a page links the video from a poster image; the documentation site can embed it directly.

## Brand

`coddy-logo-wordmark.svg` (README header), `coddy-logo-wordmark-light.svg`, `coddy-logo-mark.svg` (with halo filters), `coddy-logo-mark-flat.svg` (aliased by `coddy-favicon.svg`, the same file coddy.dev serves), `coddy-logo-mark-flat-alert.svg` (the same mark with a red alert badge, aliased by `coddy-favicon-alert.svg`), `coddy-logo-mark-icon.svg` (square, full-bleed plate, no rim), `coddy-logo-mark-light.svg`, `coddy-logo-social.svg` with its PNG exports `coddy-logo-social-1280x640.png` and `coddy-logo-social-640x320.png` (the GitHub social preview, uploaded in the repository settings). The `Dockerfile` copies `coddy-logo-mark-flat.svg`, `favicon-32.png`, `favicon.ico` and `apple-touch-icon.png` into the image for the embedded SPA. The embedded SPA writes **Coddy agent** as text in the nav rail and on the sign-in screen; the rest of the logos are for the README, the site and the favicons. The README selects the wordmark for the reader's colour scheme. The circular favicon also supplies the desktop and PWA icons. The maskable PWA icon uses the square background of `coddy-logo-mark-icon.svg` so the operating system can crop it.

## Inventory

Generated by `make docs`. "Used by" lists the files that reference the asset.

<!-- docsgen:assets:start -->

### docs/assets

| File | Size | Used by |
|------|------|---------|
| `apple-touch-icon.png` | 23 KB | Dockerfile, docs/assets/INDEX.md |
| `coddy-favicon.svg` | 24 B | docs/assets/INDEX.md |
| `coddy-logo-mark-flat-alert.svg` | 1 KB | docs/assets/INDEX.md |
| `coddy-logo-mark-flat.svg` | 809 B | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md, external/ui/src/logo-preview.html, docs/assets/INDEX.md |
| `coddy-logo-mark-icon.svg` | 839 B | external/ui/src/logo-preview.html, docs/assets/INDEX.md |
| `coddy-logo-mark-light.svg` | 992 B | external/ui/src/logo-preview.html, docs/assets/INDEX.md |
| `coddy-logo-mark.svg` | 2 KB | external/ui/src/logo-preview.html, docs/assets/INDEX.md |
| `coddy-logo-social-1280x640.png` | 109 KB | docs/assets/INDEX.md |
| `coddy-logo-social-640x320.png` | 48 KB | docs/assets/INDEX.md |
| `coddy-logo-social.svg` | 3 KB | docs/assets/INDEX.md |
| `coddy-logo-wordmark-light.svg` | 6 KB | README.md, external/ui/src/logo-preview.html, docs/assets/INDEX.md |
| `coddy-logo-wordmark.svg` | 6 KB | README.md, external/ui/src/logo-preview.html, docs/assets/INDEX.md |
| `compact-model-picker-open-dark-1280.png` | 201 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `compact-reasoning-picker-open-dark-1280.png` | 257 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `compaction-model-open-dark-1280.png` | 139 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `composer-attachment-thumbnail-dark-1280.png` | 194 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `composer-expanded-dark-1280.png` | 214 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `composer-improve-prompt-dark-1280.png` | 228 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `confirm-delete-chat-dark-1280.png` | 95 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `console-clickable-link-message-dark-1920.png` | 9 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `env-menu-states-dark-1280.png` | 282 KB | docs/operate/remote.md, docs/ru/operate/remote.md |
| `favicon-32.png` | 2 KB | Dockerfile, docs/assets/INDEX.md |
| `favicon.ico` | 3 KB | Dockerfile, docs/assets/INDEX.md |
| `git-tool-approval-dark-1280.png` | 596 KB | docs/reference/tools.md, docs/ru/reference/tools.md |
| `localization-ru-wide.png` | 224 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `mcp-image-preview-dark-1280.png` | 280 KB | docs/features/images.md, docs/ru/features/images.md |
| `modes-menu-dark-1280.png` | 180 KB | docs/features/modes.md, docs/ru/features/modes.md |
| `modes-pill-hero-dark-1280.png` | 176 KB | docs/features/modes.md, docs/ru/features/modes.md |
| `nav-rail-wide-1920.png` | 276 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `nav-topbar-mobile-390.png` | 91 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `phone-transcript-mcp-row-dark-375.png` | 125 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `plan-document-card-dark-1280.png` | 239 KB | docs/features/modes.md, docs/ru/features/modes.md |
| `preview-server-task-dark-1280.png` | 216 KB | docs/features/preview-server.md, docs/ru/features/preview-server.md |
| `queue-stop-continued-dark-1280.png` | 642 KB | docs/features/message-queue.md, docs/ru/features/message-queue.md |
| `read-image-preview-dark-1280.png` | 166 KB | docs/features/images.md, docs/ru/features/images.md, docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `reasoning-levels-dark-1280.png` | 177 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `ref-navbar-narrow-tooltips-accent.png` | 16 KB | specs/ui/layout.md |
| `scheduler-tool-cards-dark-1280.png` | 197 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `screenshot-console-chat.png` | 50 KB | README.md, docs/getting-started/quickstart.md, docs/ru/getting-started/quickstart.md |
| `screenshot-console-login-hint.png` | 40 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `screenshot-console-models.png` | 71 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `screenshot-console-start.png` | 41 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `screenshot-fullhd-chat.png` | 289 KB | docs/getting-started/quickstart.md, docs/ru/getting-started/quickstart.md |
| `screenshot-fullhd-history.png` | 191 KB | docs/features/sessions.md, docs/ru/features/sessions.md |
| `screenshot-fullhd-scheduler-job.png` | 214 KB | docs/operate/scheduler.md, docs/ru/operate/scheduler.md |
| `screenshot-fullhd-scheduler.png` | 223 KB | docs/operate/scheduler.md, docs/ru/operate/scheduler.md |
| `screenshot-fullhd-settings-appearance.png` | 629 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `screenshot-fullhd-settings-hooks.png` | 183 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `screenshot-fullhd-settings-mcp.png` | 196 KB | docs/operate/security.md, docs/ru/operate/security.md |
| `screenshot-fullhd-settings-skills.png` | 685 KB | docs/features/skills.md, docs/ru/features/skills.md |
| `screenshot-fullhd-settings.png` | 186 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `screenshot-fullhd-start.png` | 757 KB | README.md |
| `screenshot-fullhd-tasks.png` | 312 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `screenshot-hooks-notice-dark.png` | 199 KB | docs/features/hooks.md, docs/operate/security.md, docs/ru/features/hooks.md, docs/ru/operate/security.md, docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `screenshot-hooks-notice-light.png` | 162 KB | docs/features/hooks.md, docs/ru/features/hooks.md |
| `screenshot-mobile-chat.png` | 101 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `screenshot-mobile-start.png` | 258 KB | README.md |
| `screenshot-tool-previews-dark.png` | 195 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `screenshot-tool-previews-overflow-dark.png` | 107 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `scroll-to-bottom-visible-dark-1280.png` | 203 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `session-changes-image-rich-dark-1280.png` | 207 KB | docs/surfaces/web-ui.md |
| `session-changes-image-rich-dark-390.png` | 73 KB | docs/surfaces/web-ui.md |
| `session-changes-large-diff-hidden-dark-1280.png` | 117 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `session-changes-large-diff-hidden-dark-390.png` | 51 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `session-changes-review-controls-dark-1280.png` | 152 KB | docs/surfaces/web-ui.md |
| `session-changes-review-controls-dark-390.png` | 106 KB | docs/surfaces/web-ui.md |
| `session-changes-review-window-dark-1280.png` | 69 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `session-start-preparing-dark-1280.png` | 214 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `session-title-naming-dark-1280.png` | 142 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `sessions-history-filters-dark-1280.png` | 164 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `sessions-history-filters-phone-dark-390.png` | 50 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `sessions-history-grouping-dark-1280.png` | 143 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `sessions-history-pinned-dark-1280.png` | 170 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `sessions-history-row-menu-dark-1280.png` | 146 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `sessions-history-state-dots-dark-1280.png` | 100 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `sessions-history-tag-editor-dark-1280.png` | 148 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `sessions-management-table-dark-1280.png` | 196 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md, specs/ui/settings.md |
| `settings-field-hint-dark-1280.png` | 141 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-model-form-context-window-dark-1280.png` | 135 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-model-stream-toggle-dark-1280.png` | 134 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-neuraldeep-endpoint-mismatch-wide.png` | 388 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-neuraldeep-signin-dark-1280.png` | 375 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-provider-models-dark-1280.png` | 127 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-provider-proxy-dark-1280.png` | 134 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-save-done-dark-1280.png` | 110 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-switch-field-models-390.png` | 52 KB | specs/ui/settings.md |
| `settings-switch-field-models-rows-1280.png` | 7 KB | specs/ui/settings.md |
| `settings-switch-field-skills-rows-1280.png` | 6 KB | specs/ui/settings.md |
| `settings-toolsets-dark-1280.png` | 181 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-unsaved-dark-1280.png` | 179 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-unsaved-light-1280.png` | 170 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `subagent-context-open-dark-1280.png` | 551 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `tgfake-chat-dark-1280.png` | 127 KB | docs/ru/surfaces/gateway.md, docs/surfaces/gateway.md |
| `tgfake-mini-app-dark-1280.png` | 304 KB | docs/ru/surfaces/gateway.md, docs/surfaces/gateway.md |
| `thinking-block-open-dark-1280.png` | 227 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `todo-tool-preview-dark.png` | 237 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `transcript-earlier-loading-dark-1280.png` | 210 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `transcript-long-dialog-1280.png` | 214 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `transcript-quote-dark-1280.png` | 306 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `turn-progress-live-line-dark-1280.png` | 184 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `update-report-dark-1920.png` | 296 KB | docs/getting-started/update.md, docs/ru/getting-started/update.md |
| `views-toolbar-dark-1280.png` | 574 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `views-toolbar-dark-390.png` | 270 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `web-search-deepseek-settings-dark-1280.png` | 97 KB | docs/features/web-search.md, docs/ru/features/web-search.md |
| `webui-sign-in-dark-1280.png` | 19 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `work-indicator-dark-1280.png` | 775 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `workspace-bar-worktree-dark-1280.png` | 50 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `workspace-files-window-dark-1280.png` | 83 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `workspace-files-window-dark-390.png` | 52 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `workspace-files-window-html-preview-dark-1280.png` | 62 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `workspace-files-window-image-menu-dark-1280.png` | 86 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `workspace-files-window-light-1280.png` | 67 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `workspace-files-window-pdf-dark-1280.png` | 58 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `workspace-files-window-svg-dark-1280.png` | 74 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |

### docs/assets/acp-provider

| File | Size | Used by |
|------|------|---------|
| `acp-provider-answer-dark-1280.png` | 278 KB | docs/features/acp-provider.md, docs/ru/features/acp-provider.md |
| `acp-provider-model-picker-dark-1280.png` | 264 KB | docs/features/acp-provider.md, docs/ru/features/acp-provider.md |
| `acp-provider-models-dark-1280.png` | 190 KB | docs/features/acp-provider.md, docs/ru/features/acp-provider.md |
| `acp-provider-permission-dark-1280.png` | 258 KB | docs/features/acp-provider.md, docs/ru/features/acp-provider.md |
| `acp-provider-settings-dark-1280.png` | 189 KB | docs/features/acp-provider.md, docs/ru/features/acp-provider.md |
| `acp-provider-system-prompt-dark-1280.png` | 369 KB | docs/features/acp-provider.md, docs/ru/features/acp-provider.md |
| `cursor-provider-settings-dark-1280.png` | 356 KB | docs/features/acp-provider.md, docs/ru/features/acp-provider.md |
| `cursor-team-spending-partial-dark-1280.png` | 390 KB | docs/features/acp-provider.md, docs/ru/features/acp-provider.md |
| `pi-usage-month-dark-1280.png` | 558 KB | docs/features/acp-provider.md, docs/ru/features/acp-provider.md |

### docs/assets/background-tasks

| File | Size | Used by |
|------|------|---------|
| `background-tasks-header-opener-dark-1280.png` | 356 KB | docs/features/background-tasks.md, docs/ru/features/background-tasks.md |
| `background-tasks-wake-bell-dark-1280.png` | 199 KB | docs/features/background-tasks.md, docs/ru/features/background-tasks.md |

### docs/assets/browser

| File | Size | Used by |
|------|------|---------|
| `browser-approval-dark-420.png` | 14 KB | docs/features/browser.md, docs/ru/features/browser.md |
| `browser-panel-chrome-dark-1280.png` | 364 KB | docs/features/browser.md, docs/ru/features/browser.md |
| `browser-panel-remote-dark-420.png` | 210 KB | docs/features/browser.md, docs/ru/features/browser.md |
| `browser-settings-dark-1280.png` | 124 KB | docs/features/browser.md, docs/ru/features/browser.md |
| `browser-working-dark-1280.png` | 34 KB | docs/features/browser.md, docs/ru/features/browser.md |

### docs/assets/built-in-docs

| File | Size | Used by |
|------|------|---------|
| `reader-page-dark-1280.png` | 141 KB | docs/features/built-in-docs.md, docs/ru/features/built-in-docs.md, docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md, specs/ui/components.md |
| `reader-search-dark-1280.png` | 163 KB | docs/features/built-in-docs.md, docs/ru/features/built-in-docs.md |

### docs/assets/canvas

| File | Size | Used by |
|------|------|---------|
| `canvas-board-dark-1280.png` | 126 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `canvas-board-dark-390.png` | 57 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `canvas-board-light-1280.png` | 84 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `canvas-comment-dark-1280.png` | 138 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `canvas-compose-dark-1280.png` | 139 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `canvas-compose-dark-390.png` | 69 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `canvas-draw-draft-dark-1280.png` | 115 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `canvas-held-dark-1280.png` | 124 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `canvas-obsidian-dark-1280.png` | 122 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `canvas-present-dark-390.png` | 54 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `canvas-search-dark-1280.png` | 124 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `canvas-session-dark-1280.png` | 565 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `canvas-source-editor-dark-1280.png` | 120 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `canvas-trust-dark-1280.png` | 137 KB | docs/features/canvas.md, docs/ru/features/canvas.md |

### docs/assets/cli-tui

| File | Size | Used by |
|------|------|---------|
| `09-usage-footer.png` | 61 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `10-usage-warning.png` | 143 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `11-usage-blocked.png` | 234 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `12-usage-resuming.png` | 162 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `13-subagent-delegation.png` | 252 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `14-turn-progress.png` | 146 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `15-tasks-overlay.png` | 220 KB | docs/features/background-tasks.md, docs/ru/features/background-tasks.md, docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `16-tasks-output.png` | 235 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `17-tasks-wake.png` | 211 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `18-mention-list.png` | 102 KB | docs/features/mentions.md, docs/ru/features/mentions.md, docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `19-docs-search.png` | 358 KB | docs/features/built-in-docs.md, docs/ru/features/built-in-docs.md, docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `20-docs-page.png` | 298 KB | docs/features/built-in-docs.md, docs/ru/features/built-in-docs.md |
| `21-mcp-connecting.png` | 62 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `22-mcp-connecting-turn.png` | 78 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `23-short-terminal-selector.png` | 42 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `login-provider-picker-dark-1280.png` | 195 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `login-signed-in-dark-1280.png` | 168 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `remote-suggestion-accepted-dark-1280.png` | 14 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `remote-suggestion-accepted-dark-390.png` | 11 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `remote-suggestion-hint-dark-1280.png` | 14 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `remote-suggestion-hint-dark-390.png` | 11 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `slash-search-init-dark-1280.png` | 33 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `subagent-resume-dark-1280.png` | 23 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `tool-progress-collapsed-dark-1280.png` | 38 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `tool-progress-expanded-dark-1280.png` | 90 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |

### docs/assets/codex-persistent

| File | Size | Used by |
|------|------|---------|
| `persistent-console-dark-1280.png` | 27 KB | docs/features/codex-persistent.md, docs/ru/features/codex-persistent.md |
| `persistent-menu-dark-1280.png` | 532 KB | docs/features/codex-persistent.md, docs/ru/features/codex-persistent.md |

### docs/assets/compaction

| File | Size | Used by |
|------|------|---------|
| `command-preview-enabled-dark-1280.png` | 404 KB | docs/features/compaction.md, docs/ru/features/compaction.md |
| `compact-row-running-dark-1280.png` | 219 KB | docs/features/compaction.md, docs/ru/features/compaction.md |
| `compaction-defaults-dark-1280.png` | 437 KB | docs/features/compaction.md, docs/ru/features/compaction.md |
| `context-popover-threshold-dark-1280.png` | 580 KB | docs/features/compaction.md, docs/ru/features/compaction.md |
| `context-window-after-dark-1280.png` | 189 KB | docs/features/compaction.md, docs/ru/features/compaction.md |
| `context-window-after-dark-390.png` | 63 KB | docs/features/compaction.md, docs/ru/features/compaction.md |
| `context-window-before-dark-1280.png` | 182 KB | docs/features/compaction.md, docs/ru/features/compaction.md |
| `context-window-before-dark-390.png` | 62 KB | docs/features/compaction.md, docs/ru/features/compaction.md |
| `summary-instructions-dark-1280.png` | 365 KB | docs/features/compaction.md, docs/ru/features/compaction.md |

### docs/assets/console

| File | Size | Used by |
|------|------|---------|
| `kimi-picker-dark-1280.png` | 11 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `tool-input-preparing-dark-1280.png` | 22 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `tool-title-completed-dark-1280.png` | 11 KB | docs/reference/tools.md, docs/ru/reference/tools.md |
| `update-confirmation-dark-1280.png` | 49 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |

### docs/assets/dashboard

| File | Size | Used by |
|------|------|---------|
| `dashboard-board-dark-1280.png` | 156 KB | docs/ru/surfaces/dashboard.md, docs/surfaces/dashboard.md |
| `dashboard-board-dark-390.png` | 60 KB | docs/ru/surfaces/dashboard.md, docs/surfaces/dashboard.md |
| `dashboard-board-light-1280.png` | 85 KB | docs/ru/surfaces/dashboard.md, docs/surfaces/dashboard.md |
| `dashboard-card-menu-dark-1280.png` | 159 KB | docs/ru/surfaces/dashboard.md, docs/surfaces/dashboard.md |
| `dashboard-limits-dark-1280.png` | 151 KB | docs/ru/surfaces/dashboard.md, docs/surfaces/dashboard.md |
| `dashboard-selection-dark-1280.png` | 164 KB | docs/ru/surfaces/dashboard.md, docs/surfaces/dashboard.md |
| `dashboard-settings-dark-1280.png` | 366 KB | docs/ru/surfaces/dashboard.md, docs/surfaces/dashboard.md |

### docs/assets/decisions

| File | Size | Used by |
|------|------|---------|
| `decisions-model-dark-1280.png` | 367 KB | docs/features/decisions.md, docs/ru/features/decisions.md |
| `decisions-provider-dark-1280.png` | 368 KB | docs/features/decisions.md, docs/ru/features/decisions.md |
| `decisions-settings-dark-1280.png` | 340 KB | docs/features/decisions.md, docs/ru/features/decisions.md |

### docs/assets/desktop

| File | Size | Used by |
|------|------|---------|
| `desktop-copy-link-dark-1280.png` | 576 KB | docs/ru/surfaces/desktop.md, docs/surfaces/desktop.md |
| `desktop-detached-dark-1280.png` | 461 KB | docs/ru/surfaces/desktop.md, docs/surfaces/desktop.md |
| `desktop-menu-dark-1280.png` | 564 KB | docs/ru/surfaces/desktop.md, docs/surfaces/desktop.md |
| `desktop-native-window-dark-1280.png` | 782 KB | docs/ru/surfaces/desktop.md, docs/surfaces/desktop.md |
| `desktop-tab-drag-dark-1280.png` | 576 KB | docs/ru/surfaces/desktop.md, docs/surfaces/desktop.md |
| `desktop-tabs-dark-1280.png` | 599 KB | docs/ru/surfaces/desktop.md, docs/surfaces/desktop.md |
| `desktop-tabs-light-1280.png` | 210 KB | docs/ru/surfaces/desktop.md, docs/surfaces/desktop.md |
| `desktop-tiled-handoff-dark-1280.png` | 244 KB | docs/ru/surfaces/desktop.md, docs/surfaces/desktop.md |

### docs/assets/diagrams

| File | Size | Used by |
|------|------|---------|
| `background-tasks.html` | 13 KB | scripts/render-diagrams.sh |
| `background-tasks.png` | 769 KB | docs/features/background-tasks.md, docs/ru/features/background-tasks.md |
| `browser-flow.html` | 7 KB | scripts/render-diagrams.sh |
| `browser-flow.png` | 511 KB | docs/features/browser.md, docs/ru/features/browser.md |
| `canvas-edit.html` | 2 KB | scripts/render-diagrams.sh |
| `canvas-edit.png` | 151 KB | docs/features/canvas.md, docs/ru/features/canvas.md |
| `chat-image-generation.html` | 2 KB | scripts/render-diagrams.sh |
| `chat-image-generation.png` | 175 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `codex-cache-baseline.html` | 1 KB | scripts/render-diagrams.sh |
| `codex-cache-baseline.png` | 155 KB | docs/reference/environment-variables.md, docs/ru/reference/environment-variables.md |
| `codex-reasoning.html` | 2 KB | scripts/render-diagrams.sh |
| `codex-reasoning.png` | 160 KB | docs/features/session-settings.md, docs/ru/features/session-settings.md |
| `command-preview.html` | 4 KB | scripts/render-diagrams.sh |
| `command-preview.png` | 280 KB | docs/features/compaction.md, docs/ru/features/compaction.md |
| `compaction-chain.html` | 8 KB | scripts/render-diagrams.sh |
| `compaction-chain.png` | 577 KB | docs/features/compaction.md, docs/ru/features/compaction.md |
| `compaction-flow.html` | 14 KB | scripts/render-diagrams.sh |
| `compaction-flow.png` | 842 KB | docs/features/compaction.md, docs/ru/features/compaction.md |
| `decisions.html` | 1 KB | scripts/render-diagrams.sh |
| `decisions.png` | 122 KB | docs/features/decisions.md, docs/ru/features/decisions.md |
| `desktop-window.html` | 9 KB | scripts/render-diagrams.sh |
| `desktop-window.png` | 614 KB | docs/ru/surfaces/desktop.md, docs/surfaces/desktop.md |
| `diagram.css` | 7 KB | docs/assets/INDEX.md, docs/assets/diagrams/background-tasks.html, docs/assets/diagrams/browser-flow.html, docs/assets/diagrams/canvas-edit.html, docs/assets/diagrams/chat-image-generation.html, docs/assets/diagrams/codex-cache-baseline.html, docs/assets/diagrams/codex-reasoning.html, docs/assets/diagrams/command-preview.html, docs/assets/diagrams/compaction-chain.html, docs/assets/diagrams/compaction-flow.html, docs/assets/diagrams/decisions.html, docs/assets/diagrams/desktop-window.html, docs/assets/diagrams/extensions-v2.html, docs/assets/diagrams/extensions-v3-messenger.html, docs/assets/diagrams/hooks-lifecycle.html, docs/assets/diagrams/host-credentials.html, docs/assets/diagrams/local-wallpapers.html, docs/assets/diagrams/mcp-oauth.html, docs/assets/diagrams/mcp-servers.html, docs/assets/diagrams/persistent-turn.html, docs/assets/diagrams/project-archive.html, docs/assets/diagrams/provider-consent.html, docs/assets/diagrams/provider-transport.html, docs/assets/diagrams/queue-interrupt.html, docs/assets/diagrams/responses-replay.html, docs/assets/diagrams/rules-context.html, docs/assets/diagrams/scheduler-handoff.html, docs/assets/diagrams/serve-runtime.html, docs/assets/diagrams/session-archive.html, docs/assets/diagrams/statistics-history.html, docs/assets/diagrams/subagents-spawn.html, docs/assets/diagrams/swarm-dispatch.html, docs/assets/diagrams/system-prompt.html, docs/assets/diagrams/tool-scripts.html, docs/assets/diagrams/ui-extensions.html, docs/assets/diagrams/update-flow.html, docs/assets/diagrams/wayland-sharing.html, docs/assets/diagrams/workspace-groups.html |
| `diagram.js` | 5 KB | docs/assets/INDEX.md, docs/assets/diagrams/background-tasks.html, docs/assets/diagrams/browser-flow.html, docs/assets/diagrams/canvas-edit.html, docs/assets/diagrams/chat-image-generation.html, docs/assets/diagrams/codex-cache-baseline.html, docs/assets/diagrams/codex-reasoning.html, docs/assets/diagrams/command-preview.html, docs/assets/diagrams/compaction-chain.html, docs/assets/diagrams/compaction-flow.html, docs/assets/diagrams/decisions.html, docs/assets/diagrams/desktop-window.html, docs/assets/diagrams/extensions-v2.html, docs/assets/diagrams/extensions-v3-messenger.html, docs/assets/diagrams/hooks-lifecycle.html, docs/assets/diagrams/host-credentials.html, docs/assets/diagrams/local-wallpapers.html, docs/assets/diagrams/mcp-oauth.html, docs/assets/diagrams/mcp-servers.html, docs/assets/diagrams/persistent-turn.html, docs/assets/diagrams/project-archive.html, docs/assets/diagrams/provider-consent.html, docs/assets/diagrams/provider-transport.html, docs/assets/diagrams/queue-interrupt.html, docs/assets/diagrams/responses-replay.html, docs/assets/diagrams/rules-context.html, docs/assets/diagrams/scheduler-handoff.html, docs/assets/diagrams/serve-runtime.html, docs/assets/diagrams/session-archive.html, docs/assets/diagrams/statistics-history.html, docs/assets/diagrams/subagents-spawn.html, docs/assets/diagrams/swarm-dispatch.html, docs/assets/diagrams/system-prompt.html, docs/assets/diagrams/tool-scripts.html, docs/assets/diagrams/ui-extensions.html, docs/assets/diagrams/update-flow.html, docs/assets/diagrams/wayland-sharing.html, docs/assets/diagrams/workspace-groups.html |
| `extensions-v2.html` | 2 KB | scripts/render-diagrams.sh |
| `extensions-v2.png` | 199 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `extensions-v3-messenger.html` | 3 KB | scripts/render-diagrams.sh |
| `extensions-v3-messenger.png` | 202 KB | docs/features/extensions.md, docs/features/messenger-extensions.md, docs/ru/features/extensions.md, docs/ru/features/messenger-extensions.md |
| `hooks-lifecycle.html` | 12 KB | scripts/render-diagrams.sh |
| `hooks-lifecycle.png` | 815 KB | docs/features/hooks.md, docs/ru/features/hooks.md |
| `host-credentials.html` | 2 KB | scripts/render-diagrams.sh |
| `host-credentials.png` | 184 KB | docs/operate/security.md, docs/ru/operate/security.md |
| `local-wallpapers.html` | 4 KB | scripts/render-diagrams.sh |
| `local-wallpapers.png` | 378 KB | docs/reference/http-api.md, docs/ru/reference/http-api.md |
| `mcp-oauth.html` | 2 KB | scripts/render-diagrams.sh |
| `mcp-oauth.png` | 147 KB | docs/features/mcp.md, docs/ru/features/mcp.md |
| `mcp-servers.html` | 13 KB | scripts/render-diagrams.sh |
| `mcp-servers.png` | 746 KB | docs/features/mcp.md, docs/ru/features/mcp.md |
| `persistent-turn.html` | 1 KB | scripts/render-diagrams.sh |
| `persistent-turn.png` | 139 KB | docs/features/codex-persistent.md, docs/ru/features/codex-persistent.md |
| `project-archive.html` | 1 KB | scripts/render-diagrams.sh |
| `project-archive.png` | 128 KB | docs/features/workspace-groups.md, docs/ru/features/workspace-groups.md |
| `provider-consent.html` | 1 KB | scripts/render-diagrams.sh |
| `provider-consent.png` | 108 KB | docs/features/provider-consent.md, docs/ru/features/provider-consent.md |
| `provider-transport.html` | 1 KB | scripts/render-diagrams.sh |
| `provider-transport.png` | 116 KB | docs/features/provider-consent.md, docs/ru/features/provider-consent.md |
| `queue-interrupt.html` | 4 KB | scripts/render-diagrams.sh |
| `queue-interrupt.png` | 312 KB | docs/features/message-queue.md, docs/ru/features/message-queue.md |
| `responses-replay.html` | 2 KB | scripts/render-diagrams.sh |
| `responses-replay.png` | 232 KB | docs/reference/config.md, docs/ru/reference/config.md |
| `rules-context.html` | 10 KB | scripts/render-diagrams.sh |
| `rules-context.png` | 647 KB | docs/features/rules.md, docs/ru/features/rules.md |
| `scheduler-handoff.html` | 2 KB | scripts/render-diagrams.sh |
| `scheduler-handoff.png` | 179 KB | docs/operate/scheduler.md, docs/ru/operate/scheduler.md |
| `serve-runtime.html` | 15 KB | scripts/render-diagrams.sh |
| `serve-runtime.png` | 786 KB | docs/operate/serve.md, docs/ru/operate/serve.md |
| `session-archive.html` | 1 KB | scripts/render-diagrams.sh |
| `session-archive.png` | 75 KB | docs/features/session-export.md, docs/ru/features/session-export.md |
| `statistics-history.html` | 2 KB | scripts/render-diagrams.sh |
| `statistics-history.png` | 174 KB | docs/features/statistics.md, docs/ru/features/statistics.md |
| `subagents-spawn.html` | 13 KB | scripts/render-diagrams.sh |
| `subagents-spawn.png` | 754 KB | docs/features/subagents.md, docs/ru/features/subagents.md |
| `swarm-dispatch.html` | 4 KB | scripts/render-diagrams.sh |
| `swarm-dispatch.png` | 325 KB | docs/operate/swarm.md, docs/ru/operate/swarm.md |
| `system-prompt.html` | 10 KB | scripts/render-diagrams.sh |
| `system-prompt.png` | 678 KB | docs/contributing/react-agent.md, docs/ru/contributing/react-agent.md |
| `tool-scripts.html` | 3 KB | scripts/render-diagrams.sh |
| `tool-scripts.png` | 223 KB | docs/features/tool-scripts.md, docs/ru/features/tool-scripts.md |
| `ui-extensions.html` | 5 KB | scripts/render-diagrams.sh |
| `ui-extensions.png` | 433 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `update-flow.html` | 6 KB | scripts/render-diagrams.sh |
| `update-flow.png` | 401 KB | docs/getting-started/update.md, docs/ru/getting-started/update.md |
| `wayland-sharing.html` | 1 KB | scripts/render-diagrams.sh |
| `wayland-sharing.png` | 181 KB | docs/features/tool-scripts.md, docs/ru/features/tool-scripts.md |
| `workspace-groups.html` | 1 KB | scripts/render-diagrams.sh |
| `workspace-groups.png` | 128 KB | docs/features/workspace-groups.md, docs/ru/features/workspace-groups.md |

### docs/assets/extensions

| File | Size | Used by |
|------|------|---------|
| `dashboard-toolbar-dark-1280.png` | 145 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `extensions-approval-dark-1280.png` | 281 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `extensions-custom-mode-dark-1280.png` | 545 KB | docs/features/modes.md, docs/ru/features/modes.md |
| `extensions-events-dark-1280.png` | 267 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `extensions-field-dark-1280.png` | 349 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `extensions-mcp-card-dark-1280.png` | 546 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `extensions-network-dark-1280.png` | 247 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `extensions-page-dark-1280.png` | 270 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `extensions-page-light-1280.png` | 93 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `extensions-settings-dark-1280.png` | 363 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `extensions-settings-light-1280.png` | 187 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `extensions-stream-dark-1280.png` | 269 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `extensions-v2-settings-dark-1280.png` | 335 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `filetree-console-dark-1280.png` | 17 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `filetree-panel-dark-1280.png` | 593 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `filetree-panel-dark-390.png` | 228 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `foxxy-context-optimizer-dark-1280.png` | 659 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `project-desk-code-dark-1280.png` | 704 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `project-desk-search-dark-390.png` | 248 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `provider-studio-setup-dark-1280.png` | 325 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `provider-studio-setup-dark-390.png` | 81 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `review-desk-composer-dark-1280.png` | 686 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `scratchpad-editor-dark-1280.png` | 29 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `scratchpad-full-dark-1280.png` | 6 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `scratchpad-popup-dark-1280.png` | 24 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `workbench-preview-dark-1280.png` | 702 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `workbench-preview-dark-390.png` | 243 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `workspace-tabs-code-dark-390.png` | 239 KB | docs/features/extensions.md, docs/ru/features/extensions.md |
| `workspace-tabs-cowork-dark-1280.png` | 570 KB | docs/features/extensions.md, docs/ru/features/extensions.md |

### docs/assets/generation-speed

| File | Size | Used by |
|------|------|---------|
| `generation-speed-completed-dark-1280.png` | 748 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `generation-speed-console-completed-dark-1280.png` | 182 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `generation-speed-live-dark-1280.png` | 925 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |

### docs/assets/git-worktree

| File | Size | Used by |
|------|------|---------|
| `worktree-project-group-dark-1920.png` | 166 KB | docs/features/worktrees.md, docs/ru/features/worktrees.md |

### docs/assets/http-requests

| File | Size | Used by |
|------|------|---------|
| `http-request-answer-dark-1280.png` | 209 KB | docs/features/http-requests.md, docs/ru/features/http-requests.md |
| `http-request-default-headers-settings-dark-1280.png` | 133 KB | docs/features/http-requests.md, docs/ru/features/http-requests.md |
| `http-request-permission-dark-1280.png` | 209 KB | docs/features/http-requests.md, docs/ru/features/http-requests.md |

### docs/assets/mcp

| File | Size | Used by |
|------|------|---------|
| `mcp-console-dark-1280.png` | 41 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `mcp-load-error-dark-1280.png` | 116 KB | docs/features/mcp.md, docs/ru/features/mcp.md |
| `mcp-mutation-error-dark-1280.png` | 146 KB | docs/features/mcp.md, docs/ru/features/mcp.md |
| `mcp-settings-dark-1280.png` | 145 KB | docs/features/mcp.md |
| `mcp-settings-ru-dark-1280.png` | 438 KB | docs/ru/features/mcp.md |
| `tool-schema-error-dark-1280.png` | 29 KB | docs/features/mcp.md, docs/ru/features/mcp.md |
| `tool-schema-error-light-1280.png` | 30 KB | docs/features/mcp.md, docs/ru/features/mcp.md |

### docs/assets/memory

| File | Size | Used by |
|------|------|---------|
| `memory-child-transcript-dark-1280.png` | 192 KB | docs/features/memory.md, docs/ru/features/memory.md |
| `memory-settings-dark-1280.png` | 362 KB | docs/features/memory.md, docs/ru/features/memory.md |
| `memory-tasks-detail-dark-1280.png` | 224 KB | docs/features/memory.md, docs/ru/features/memory.md |
| `memory-tasks-running-dark-1280.png` | 156 KB | docs/features/memory.md, docs/ru/features/memory.md |

### docs/assets/mentions

| File | Size | Used by |
|------|------|---------|
| `mentions-picker-dark-1280.png` | 170 KB | docs/features/mentions.md, docs/ru/features/mentions.md |
| `mentions-session-dark-1280.png` | 180 KB | docs/features/mentions.md, docs/ru/features/mentions.md |

### docs/assets/message-queue

| File | Size | Used by |
|------|------|---------|
| `message-queue-after-turn-dark-1280.png` | 206 KB | docs/features/message-queue.md, docs/ru/features/message-queue.md |
| `message-queue-choice-dark-1280.png` | 171 KB | docs/features/message-queue.md, docs/ru/features/message-queue.md |
| `message-queue-choice-dark-390.png` | 90 KB | docs/features/message-queue.md, docs/ru/features/message-queue.md |
| `message-queue-console-choice-dark.png` | 138 KB | docs/features/message-queue.md, docs/ru/features/message-queue.md |
| `message-queue-console-modes-dark.png` | 162 KB | docs/features/message-queue.md, docs/ru/features/message-queue.md |
| `message-queue-modes-dark-1280.png` | 169 KB | docs/features/message-queue.md, docs/ru/features/message-queue.md |
| `message-queue-modes-dark-390.png` | 90 KB | docs/features/message-queue.md, docs/ru/features/message-queue.md |
| `message-queue-settings-dark-1280.png` | 133 KB | docs/features/message-queue.md, docs/ru/features/message-queue.md |
| `stop-queue-cancel-failed-dark-1280.png` | 195 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `stop-queue-remote-tui-dark-1280.png` | 34 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |

### docs/assets/messenger-extensions

| File | Size | Used by |
|------|------|---------|
| `extension-packages-dark-1280.png` | 338 KB | docs/features/messenger-extensions.md, docs/ru/features/messenger-extensions.md |

### docs/assets/monitoring

| File | Size | Used by |
|------|------|---------|
| `grafana-dashboard-dark-1280.png` | 245 KB | docs/operate/monitoring.md, docs/ru/operate/monitoring.md |
| `metrics-settings-dark-1280.png` | 166 KB | docs/operate/monitoring.md, docs/ru/operate/monitoring.md |
| `metrics-settings-dark-390.png` | 99 KB | docs/operate/monitoring.md, docs/ru/operate/monitoring.md |

### docs/assets/opencode

| File | Size | Used by |
|------|------|---------|
| `model-imported-dark-1280.png` | 392 KB | docs/features/opencode.md, docs/ru/features/opencode.md |
| `opencode-limits-dark-1280.png` | 121 KB | docs/features/opencode.md, docs/ru/features/opencode.md |

### docs/assets/opencode-login

| File | Size | Used by |
|------|------|---------|
| `after-connected-narrow.jpg` | 31 KB | docs/features/opencode.md, docs/ru/features/opencode.md |
| `after-connected-wide.jpg` | 58 KB | docs/features/opencode.md, docs/ru/features/opencode.md |
| `after-idle-narrow.jpg` | 30 KB | docs/features/opencode.md, docs/ru/features/opencode.md |
| `after-idle-wide.jpg` | 57 KB | docs/features/opencode.md, docs/ru/features/opencode.md |
| `after-pending-narrow.jpg` | 36 KB | docs/features/opencode.md, docs/ru/features/opencode.md |
| `after-pending-wide.jpg` | 64 KB | docs/features/opencode.md, docs/ru/features/opencode.md |
| `before-narrow.jpg` | 27 KB | docs/features/opencode.md, docs/ru/features/opencode.md |
| `before-wide.jpg` | 48 KB | docs/features/opencode.md, docs/ru/features/opencode.md |

### docs/assets/picture-markup

| File | Size | Used by |
|------|------|---------|
| `console-markup-window-dark-1280.png` | 394 KB | docs/features/picture-markup.md, docs/ru/features/picture-markup.md |
| `console-paste-in-web-dark-1280.png` | 274 KB | docs/features/picture-markup.md, docs/ru/features/picture-markup.md |
| `web-markup-editor-dark-1280.png` | 58 KB | docs/features/picture-markup.md, docs/ru/features/picture-markup.md |

### docs/assets/product-profiles

| File | Size | Used by |
|------|------|---------|
| `studio-home-dark-1280.png` | 651 KB | docs/features/product-profiles.md, docs/ru/features/product-profiles.md |

### docs/assets/remote

| File | Size | Used by |
|------|------|---------|
| `env-banner-cors-loopback-dark-1280.png` | 246 KB | docs/operate/remote.md, docs/ru/operate/remote.md |
| `sign-in-totp-dark-1280.png` | 41 KB | docs/operate/remote.md, docs/ru/operate/remote.md |
| `sign-in-totp-dark-390.png` | 37 KB | docs/operate/remote.md, docs/ru/operate/remote.md |

### docs/assets/scheduler

| File | Size | Used by |
|------|------|---------|
| `chat-handoff-confirm-dark-1280.png` | 614 KB | docs/operate/scheduler.md, docs/ru/operate/scheduler.md |
| `job-folder-dark-1280.png` | 326 KB | docs/operate/scheduler.md, docs/ru/operate/scheduler.md |
| `model-unavailable-dark-1280.png` | 322 KB | docs/operate/scheduler.md, docs/ru/operate/scheduler.md |
| `project-job-approve-dark-1280.png` | 182 KB | docs/operate/scheduler.md, docs/ru/operate/scheduler.md |
| `project-jobs-needs-approval-dark-1280.png` | 169 KB | docs/operate/scheduler.md, docs/ru/operate/scheduler.md |
| `run-transcript-readonly-dark-1280.png` | 248 KB | docs/operate/scheduler.md, docs/ru/operate/scheduler.md |
| `runs-detail-finished-dark-1280.png` | 139 KB | docs/operate/scheduler.md, docs/ru/operate/scheduler.md |
| `runs-panel-running-dark-1280.png` | 136 KB | docs/operate/scheduler.md, docs/ru/operate/scheduler.md |

### docs/assets/security

| File | Size | Used by |
|------|------|---------|
| `host-credentials-configured-dark-1280.png` | 394 KB | docs/operate/security.md, docs/ru/operate/security.md |

### docs/assets/service-tier

| File | Size | Used by |
|------|------|---------|
| `service-tier-console.png` | 22 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `service-tier-dark.png` | 637 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `service-tier-light.png` | 222 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `service-tier-narrow.png` | 182 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |

### docs/assets/session-export

| File | Size | Used by |
|------|------|---------|
| `console-import-dark-1280.png` | 43 KB | docs/features/session-export.md, docs/ru/features/session-export.md |
| `export-preview-dark-1280.png` | 273 KB | docs/features/session-export.md, docs/ru/features/session-export.md |
| `import-preview-dark-1280.png` | 240 KB | docs/features/session-export.md, docs/ru/features/session-export.md |

### docs/assets/session-settings

| File | Size | Used by |
|------|------|---------|
| `codex-reasoning-console-dark-1280.png` | 29 KB | docs/features/session-settings.md, docs/ru/features/session-settings.md |
| `codex-reasoning-menu-dark-1280.png` | 525 KB | docs/features/session-settings.md, docs/ru/features/session-settings.md |
| `composer-toolset-dark-1280.png` | 261 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `session-settings-agent-switch-dark-1280.png` | 174 KB | docs/features/session-settings.md, docs/ru/features/session-settings.md |
| `session-settings-composer-bypass-dark-1280.png` | 187 KB | docs/features/session-settings.md, docs/ru/features/session-settings.md, docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `session-settings-console-footer-dark.png` | 65 KB | docs/features/session-settings.md, docs/ru/features/session-settings.md, docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `session-settings-permission-dialog-dark-1280.png` | 571 KB | docs/features/session-settings.md, docs/ru/features/session-settings.md |
| `session-settings-slash-menu-dark-1280.png` | 177 KB | docs/features/session-settings.md, docs/ru/features/session-settings.md |

### docs/assets/session-supervisor

| File | Size | Used by |
|------|------|---------|
| `goal-composer-limit-dark-1280.png` | 68 KB | docs/features/session-supervisor.md, docs/ru/features/session-supervisor.md |
| `goal-console-blocked-dark-1280.png` | 283 KB | docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `goal-menu-complete-dark-1280.png` | 315 KB | docs/features/session-supervisor.md, docs/ru/features/session-supervisor.md |
| `goal-menu-complete-dark-390.png` | 95 KB | docs/features/session-supervisor.md, docs/ru/features/session-supervisor.md |
| `goal-menu-complete-light-1280.png` | 263 KB | docs/features/session-supervisor.md, docs/ru/features/session-supervisor.md |
| `goal-settings-dark-1280.png` | 123 KB | docs/features/session-supervisor.md, docs/ru/features/session-supervisor.md |

### docs/assets/skills

| File | Size | Used by |
|------|------|---------|
| `skills-marketplaces-dark-1280.png` | 411 KB | docs/features/skills.md, docs/ru/features/skills.md, docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |

### docs/assets/statistics

| File | Size | Used by |
|------|------|---------|
| `statistics-filters-dark-1280.png` | 127 KB | docs/features/statistics.md, docs/ru/features/statistics.md |
| `statistics-filters-dark-390.png` | 46 KB | docs/features/statistics.md, docs/ru/features/statistics.md |
| `statistics-import-dark-1280.png` | 144 KB | docs/features/statistics.md, docs/ru/features/statistics.md |
| `statistics-limits-dark-1280.png` | 191 KB | docs/features/statistics.md, docs/ru/features/statistics.md |
| `statistics-overview-dark-1280.png` | 176 KB | docs/features/statistics.md, docs/ru/features/statistics.md |
| `statistics-settings-dark-1280.png` | 366 KB | docs/features/statistics.md, docs/ru/features/statistics.md |
| `statistics-settings-dark-390.png` | 74 KB | docs/features/statistics.md, docs/ru/features/statistics.md |

### docs/assets/subagents

| File | Size | Used by |
|------|------|---------|
| `chat-permissions-spaced-dark-1280.png` | 194 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `chat-subagent-permission-dark-1280.png` | 176 KB | docs/features/subagents.md, docs/ru/features/subagents.md, docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md, specs/ui/transcript.md |
| `child-transcript-readonly-dark.png` | 544 KB | docs/features/subagents.md, docs/ru/features/subagents.md |
| `settings-subagents-catalog-dark-1280.png` | 438 KB | docs/features/subagents.md, docs/ru/features/subagents.md, docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `spawn-agent-card-dark-1280.png` | 589 KB | docs/features/subagents.md, docs/ru/features/subagents.md |
| `tasks-detail-agent-finished-dark.png` | 579 KB | docs/features/subagents.md, docs/ru/features/subagents.md |
| `tasks-panel-agent-running-dark.png` | 513 KB | docs/contributing/documentation.md, docs/features/subagents.md, docs/ru/contributing/documentation.md, docs/ru/features/subagents.md |

### docs/assets/subscription-usage

| File | Size | Used by |
|------|------|---------|
| `codex-usage-dark-1280.png` | 27 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `codex-usage-dark-390.png` | 23 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `devin-usage-dark-1280.png` | 21 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `devin-usage-dark-390.png` | 21 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |

### docs/assets/swarm

| File | Size | Used by |
|------|------|---------|
| `across-machines-env-menu-dark-1280.png` | 245 KB | docs/ru/tutorials/swarm-across-machines.md, docs/tutorials/swarm-across-machines.md |
| `android-node-map-dark-1280.png` | 43 KB | docs/ru/tutorials/swarm-android-nodes.md, docs/tutorials/swarm-android-nodes.md |
| `android-node-permission-dark-1280.png` | 190 KB | docs/ru/tutorials/swarm-android-nodes.md, docs/tutorials/swarm-android-nodes.md |
| `map-dark-1280.png` | 57 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `map-graph-canvas-dark-1280.png` | 50 KB | docs/operate/swarm.md, docs/ru/operate/swarm.md |
| `map-live-dark-1280.png` | 66 KB | docs/operate/swarm.md, docs/ru/operate/swarm.md |
| `map-over-node-dark-1280.png` | 54 KB | docs/operate/swarm.md, docs/ru/operate/swarm.md, docs/ru/tutorials/swarm-across-machines.md, docs/tutorials/swarm-across-machines.md |
| `node-dark-1280.png` | 179 KB | docs/operate/swarm.md, docs/ru/operate/swarm.md |
| `permission-two-relays-dark-1280.png` | 183 KB | docs/operate/swarm.md, docs/ru/operate/swarm.md, docs/ru/tutorials/swarm-remote-nodes.md, docs/tutorials/swarm-remote-nodes.md |
| `relay-chat-dark-1280.png` | 647 KB | docs/operate/swarm.md, docs/ru/operate/swarm.md |
| `relay-needs-token-dark-1280.png` | 57 KB | docs/operate/swarm.md, docs/ru/operate/swarm.md |
| `relay-settings-dark-1280.png` | 99 KB | docs/operate/swarm.md, docs/ru/operate/swarm.md |
| `remote-eval-approval-dark-1280.png` | 567 KB | docs/operate/swarm.md, docs/ru/operate/swarm.md |
| `swarm-update-map-dark-1280.png` | 113 KB | docs/operate/swarm.md, docs/ru/operate/swarm.md |

### docs/assets/syntax-highlighting

| File | Size | Used by |
|------|------|---------|
| `after-dark-1280.png` | 185 KB | docs/contributing/syntax-highlighting-audit.md, docs/ru/contributing/syntax-highlighting-audit.md |
| `after-light-1280.png` | 155 KB | docs/contributing/syntax-highlighting-audit.md, docs/ru/contributing/syntax-highlighting-audit.md |
| `after-midnight-1280.png` | 175 KB | docs/contributing/syntax-highlighting-audit.md, docs/ru/contributing/syntax-highlighting-audit.md |
| `after-monokai-1280.png` | 154 KB | docs/contributing/syntax-highlighting-audit.md, docs/ru/contributing/syntax-highlighting-audit.md |
| `after-nord-1280.png` | 186 KB | docs/contributing/syntax-highlighting-audit.md, docs/ru/contributing/syntax-highlighting-audit.md |
| `after-rose-pine-1280.png` | 181 KB | docs/contributing/syntax-highlighting-audit.md, docs/ru/contributing/syntax-highlighting-audit.md |
| `after-solarized-dark-1280.png` | 162 KB | docs/contributing/syntax-highlighting-audit.md, docs/ru/contributing/syntax-highlighting-audit.md |

### docs/assets/tool-scripts

| File | Size | Used by |
|------|------|---------|
| `automation-running-dark-1280.png` | 527 KB | docs/features/tool-scripts.md, docs/ru/features/tool-scripts.md |
| `computer-use-settings-dark-1280.png` | 371 KB | docs/features/tool-scripts.md, docs/ru/features/tool-scripts.md |

### docs/assets/ui-branch-menu

| File | Size | Used by |
|------|------|---------|
| `branch-menu-fetch-failed-dark-1280.png` | 237 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `branch-menu-refreshing-dark-1280.png` | 234 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `branch-menu-remote-dark-1280.png` | 233 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |

### docs/assets/ui-folder-picker

| File | Size | Used by |
|------|------|---------|
| `folder-picker-after-dark-1280.png` | 466 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `folder-picker-loading-dark-1280.png` | 653 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `folder-picker-new-folder-modal-dark-1280.png` | 239 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `folder-picker-phone-dark-390.png` | 66 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |

### docs/assets/ui-usage

| File | Size | Used by |
|------|------|---------|
| `settings-usage-panel-dark-1280.png` | 146 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `usage-blocked-dark-1280.png` | 192 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `usage-popover-dark-1280.png` | 189 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |

### docs/assets/video

| File | Size | Used by |
|------|------|---------|
| `android-swarm.mp4` | 2.7 MB | docs/ru/tutorials/swarm-android-nodes.md, docs/tutorials/swarm-android-nodes.md |
| `browser-panel.mp4` | 1.7 MB | docs/features/browser.md, docs/ru/features/browser.md |
| `browser-remote.mp4` | 907 KB | docs/features/browser.md, docs/ru/features/browser.md |
| `console.mp4` | 3.4 MB | README.md, docs/ru/surfaces/console.md, docs/surfaces/console.md |
| `swarm.mp4` | 2.7 MB | README.md, docs/operate/swarm.md, docs/ru/operate/swarm.md, external/ui/src/ui/markdown/Markdown.test.tsx |
| `vscode-acp.mp4` | 3.0 MB | README.md, docs/ru/surfaces/editors.md, docs/surfaces/editors.md |
| `web-ui.mp4` | 2.1 MB | README.md, docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `zed-acp.mp4` | 3.7 MB | README.md, docs/ru/surfaces/editors.md, docs/surfaces/editors.md |

### docs/assets/web-search

| File | Size | Used by |
|------|------|---------|
| `web-search-row-open-dark-1280.png` | 269 KB | docs/features/web-search.md, docs/ru/features/web-search.md |

### docs/assets/web-ui

| File | Size | Used by |
|------|------|---------|
| `answer-file-links-dark-1280.png` | 292 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `anthropic-cache-hour-dark-1280.png` | 412 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `authentication-backup-codes-dark-1280.png` | 385 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `authentication-backup-codes-dark-390.png` | 97 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `authentication-enrollment-dark-1280.png` | 366 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `browser-tab-session-title-dark-1280.png` | 500 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `chat-drafts-composer-dark-1280.png` | 568 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `chat-drafts-history-dark-1280.png` | 451 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `chat-image-generation-dark-1280.png` | 369 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `coddy-system-orbit-dark-1280.png` | 427 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `computer-use-wayland-dark-1280.png` | 400 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `context-help-dark-1280.png` | 622 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `diagrams-charts-dark-1280.png` | 273 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `diagrams-charts-light-1280.png` | 168 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `diagrams-flowchart-dark-1280.png` | 258 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `diagrams-formulas-dark-1280.png` | 271 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `diagrams-source-dark-1280.png` | 288 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `files-text-editing-dark-1280.png` | 115 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `files-text-editing-dark-390.png` | 50 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `git-branch-create-open-dark-1280.png` | 461 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `git-graph-open-dark-1280.png` | 278 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `git-graph-open-dark-390.png` | 103 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `history-folders-dark-1280.png` | 461 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `history-groups-dark-1280.png` | 474 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `history-search-late-message-dark-1280.png` | 447 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `kimi-onboarding-dark-1280.png` | 65 KB | docs/features/kimi.md, docs/ru/features/kimi.md |
| `kimi-onboarding-platform-dark-390.png` | 49 KB | docs/features/kimi.md, docs/ru/features/kimi.md |
| `late-reasoning-after-dark-1280.png` | 533 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `live-command-preparing-dark-1280.png` | 573 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `live-status-spacing-working-dark-1280.png` | 95 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `logical-model-incomplete-dark-1280.png` | 329 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `mcp-idle-timeout-dark-1280.png` | 366 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `mermaid-consent-dark-1280.png` | 597 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `message-edit-banner-dark-1280.png` | 271 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `message-edit-undo-dark-1280.png` | 254 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `model-image-generation-dark-1280.png` | 404 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `new-chat-preferences-dark-1280.png` | 585 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `node-capabilities-missing-dark-1280.png` | 464 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `notifications-setting-dark-1280.png` | 401 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `onboarding-provider-dark-1280.png` | 427 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md, specs/ui/foundations.md |
| `onboarding-provider-dark-390.png` | 113 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `onboarding-restart-dark-1280.png` | 317 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `onboarding-tour-dark-1280.png` | 412 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md, specs/ui/foundations.md |
| `phone-more-tasks-dark-390.png` | 211 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `phone-task-count-dark-390.png` | 10 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `prompt-history-open-dark-1280.png` | 588 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `prompt-recall-dark-1280.png` | 593 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `prompt-suggestion-restored-dark-1280.png` | 534 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `prompt-suggestion-restored-dark-390.png` | 227 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `prompt-suggestions-on-dark-1280.png` | 345 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `prompt-suggestions-on-dark-390.png` | 71 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `provider-enable-off-dark-1280.png` | 362 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `provider-user-agent-anthropic-dark-1280.png` | 371 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `provider-user-agent-openai-dark-1280.png` | 371 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `provider-warning-open-dark-1280.png` | 380 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `question-card-own-answer-dark-1280.png` | 273 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `response-report-open-dark-1280.png` | 295 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `response-report-open-dark-390.png` | 82 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `run-plan-active-dark-1280.png` | 584 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-authentication-oidc-dark-1280.png` | 372 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-codex-signin-dark-1280.png` | 368 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-devin-signin-dark-1280.png` | 374 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-kimi-signin-dark-1280.png` | 365 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-neuraldeep-device-dark-1280.png` | 376 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-privacy-policy-dark-1280.png` | 401 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-responses-capabilities-dark-1280.png` | 375 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-search-results-dark-1280.png` | 221 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `settings-search-results-dark-390.png` | 92 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `shared-file-deleted-dark-1280.png` | 280 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `shared-file-menu-open-dark-1280.png` | 301 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `sign-in-oidc-dark-1280.png` | 29 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `sign-in-oidc-dark-390.png` | 24 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `simple-mode-setting-dark-1280.png` | 83 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `slash-search-init-dark-1280.png` | 520 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `subagent-peers-expanded-dark-1280.png` | 627 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `subagent-steer-expanded-dark-1280.png` | 644 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `swarm-layout-controls-compact-dark-390.png` | 58 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `system-attention-dark-1280.png` | 294 KB | docs/operate/monitoring.md, docs/ru/operate/monitoring.md, docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `system-attention-dark-390.png` | 252 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `system-badge-dark-390.png` | 247 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `system-clear-light-1280.png` | 259 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `system-nometrics-dark-1280.png` | 206 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `system-stale-dark-1280.png` | 269 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `tab-status-dark-1280.png` | 3 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `table-expand-dark-1280.png` | 650 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `tablet-chat-dark-834.png` | 510 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `telegram-mini-app-mode-dark-390.png` | 55 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `telegram-mini-app-start-light-390.png` | 91 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `todo-checklist-collapsed-dark-1280.png` | 73 KB | specs/ui/transcript.md |
| `todo-checklist-running-dark-1280.png` | 274 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `tool-label-wrap-dark-390.png` | 226 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `tool-mcp-cards-dark-1280.png` | 210 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `tool-output-limit-dark-1280.png` | 644 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `tool-previews-background-dark-1280.png` | 671 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `tool-previews-expanded-dark-1280.png` | 664 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `tool-structured-cards-dark-1280.png` | 230 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `tool-structured-cards-dark-390.png` | 173 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `tool-structured-documents-dark-1280.png` | 278 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `tools-defaults-dark-1280.png` | 395 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `update-dialog-dark-1280.png` | 452 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `update-rail-dark-1280.png` | 638 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `user-message-controls-dark-1280.png` | 465 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md, specs/ui/transcript.md |
| `wallpaper-gallery-dark-1280.png` | 170 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `wallpaper-preview-dark-1280.png` | 343 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `wallpaper-setting-dark-1280.png` | 295 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |
| `zoom-controls-dark-390.png` | 42 KB | docs/ru/surfaces/web-ui.md, docs/surfaces/web-ui.md |

### docs/assets/workspace-groups

| File | Size | Used by |
|------|------|---------|
| `project-archive-menu-dark-1280.png` | 421 KB | docs/features/workspace-groups.md, docs/ru/features/workspace-groups.md |
| `workspace-groups-access-dark-1280.png` | 411 KB | docs/features/workspace-groups.md, docs/ru/features/workspace-groups.md |
| `workspace-groups-editor-dark-1280.png` | 425 KB | docs/features/workspace-groups.md, docs/ru/features/workspace-groups.md |
| `workspace-groups-editor-dark-390.png` | 83 KB | docs/features/workspace-groups.md, docs/ru/features/workspace-groups.md |
| `workspace-groups-history-dark-1280.png` | 442 KB | docs/features/workspace-groups.md, docs/ru/features/workspace-groups.md |
| `workspace-groups-primary-dark-1280.png` | 458 KB | docs/features/workspace-groups.md, docs/ru/features/workspace-groups.md |
| `workspace-groups-replace-dark-1280.png` | 449 KB | docs/features/workspace-groups.md, docs/ru/features/workspace-groups.md |
<!-- docsgen:assets:end -->
