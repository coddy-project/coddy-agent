# Statistics

Open **Statistics** in the sidebar, between the documentation and the settings. The **+** button starts a chat. The statistics page has its own address, `#/statistics`; closing it or pressing Escape returns to the previous screen.

![Token activity and saved usage](../assets/statistics/statistics-overview-dark-1280.png)

*The activity calendar and usage counters on the statistics page.*

![USD and RUB cost selection in Statistics filters](../assets/statistics/statistics-filters-dark-1280.png)

*The Filters sheet switches the estimated cost display currency.*

![Statistics currency filter on a phone](../assets/statistics/statistics-filters-dark-390.png)

*On a phone, Filters opens as a bottom sheet.*

## Recorded usage

Coddy records model calls from its agent turns across the console, the editor's ACP wire, the HTTP API, the web UI, messengers, subagents, memory and the scheduler. Each surface names itself, so the source filter tells them apart. Turns an older build recorded before the console and the ACP wire named themselves stay together under **Console and ACP**; nothing new is added to it. Direct model completions through the HTTP API are recorded too. Input, output and cached-input tokens come from provider usage. Cached input is part of input; reasoning output is part of output. Neither is added to the total a second time. A provider that reports no usage leaves that reading unavailable.

The page shows token totals, the busiest day, chats, manual requests, model calls, reasoning levels, installed and used skills, skill invocations, task duration and activity streaks. A task is one agent invocation. Its duration excludes time waiting for answers to questions or permission prompts and the agent's explicit wait for a quota reset. Total agent time sums the recorded durations, including parallel child runs; it is not elapsed calendar time. A streak counts consecutive dates with a manual request. A dash means that a value was not recorded.

Choose the last 7 days, 30 days, year, all time or a custom date range. Project, provider, model and source filters apply to the selected period. Open **Filters** to choose a project, provider, model or source; selected filters remain visible as chips. The sheet also switches the displayed cost currency. Four counters above the calendar show period tokens, active agent time, estimated cost and the current streak. The lists below the calendar group the remaining counters under Tokens, Activity and Skills. The lifetime token row covers the server's retained history. The activity chart shows the exact rolling range for the **Last 7 days** and **Last 30 days** presets. The year, all-time and custom selections show the final year, even when a custom range is shorter. Choose **Days**, **Weeks** or **Total**. Daily boundaries use the browser's time zone unless **Settings → Statistics** sets an IANA zone for the server, which the page then asks for.

## Switching the collection off

**Settings → Statistics → Collect statistics** turns the recording off. With it
off this machine records no turn and no provider call, and the sidebar stops
offering the page, since there would be nothing to draw. What is already
recorded stays on disk; the reset below is what removes it. Switching the
collection back on starts recording again from that moment.

![Statistics settings with USD/RUB rate and per-model tariff currency](../assets/statistics/statistics-settings-dark-1280.png)

*The manual USD/RUB rate and a custom model price with its own currency.*

![Statistics settings and model currency on a phone](../assets/statistics/statistics-settings-dark-390.png)

*On a phone, the three rates share one row and the currency selector has its own row.*

## Storage and cleanup

The counters live under `<home>/statistics/`, apart from session bundles. Monthly `.jsonl` journals keep call records and turn checkpoints; `settings.json` keeps the dataset identity, time zone, display currency, USD/RUB rate, prices, import progress and cleanup cutoff. Writes are serialized across Coddy processes sharing the same home. The last complete checkpoint wins; an unfinished final journal record is dropped before the next append. No prompt, answer, tool arguments or credential is copied into this store.

Statistics survive a restart and deletion of a chat. Coddy keeps them indefinitely. **Settings → Statistics → Reset statistics** removes every counter and starts the count again. It asks first, and says that the chats stay as they are and that the reset cannot be undone. The saved cutoff also excludes those records from later historical imports. A backup of the statistics directory is required to restore cleared counters.

## Importing old chats

The first visit offers to import old chats or skip the import. **Settings → Statistics** can start it later. Import runs in the background across archived chats, print runs, scheduler sessions and nested subagents. The chat's work continues while the page shows the Coddy work indicator, processed and total chat counts, and a progress bar. Leaving the page does not stop the import. An interrupted import can be started again; stable record identities prevent duplication.

![Historical import progress](../assets/statistics/statistics-import-dark-1280.png)

*The import runs on the server while its progress is shown in the browser.*

Import restores dated user requests and the most recently saved usage sample from each old `stats.json`. That file did not keep the entire chat's usage, so it cannot reconstruct a lifetime total or a daily history of every model call. Old skill invocations, cache usage, reasoning settings and durations excluding human waits remain unavailable when the transcript did not record them. Newly collected turns are excluded from the historical import.

## Estimated cost and export

For OpenCode, Coddy uses the base text rates for input, output and cache reads from the most recent model list in memory. Custom tariffs take precedence. If the gateway supplies no price or the list has yet to load, Coddy falls back to the embedded models.dev catalog. Other providers use that catalog by default. Opening Statistics sends no catalog request. Estimates exclude time-of-day pricing. In **Overview**, use **Filters** to switch the displayed estimate between USD and RUB; the view defaults to USD. **Settings → Statistics** stores a manual USD/RUB rate, default 90, which appears below the cost counter. Each custom model tariff selects USD or RUB and defaults to USD. RUB tariffs convert to canonical USD for accounting; stored costs and exports remain in USD. Expand **Custom prices** only to override a tariff or price an unlisted model. Enter input, output and cached-input rates per million tokens in each model's selected currency for a model id or `provider/model`; a provider-specific override takes priority. Zero represents a free model. Catalog estimates are calculated when counters are read, so a later custom tariff can replace them. A custom estimate saved with a call stays unchanged. Calls without a known price are counted beside the partial estimate. The estimate excludes subscriptions and separately billed tools.

If the embedded catalog lists a long-context rate, Coddy applies it to the entire call when the input token count exceeds the threshold. For example, with a threshold of 100,000 tokens, a prompt of exactly 100,000 tokens still qualifies for the base rate. Cache reads and writes count toward the threshold. Output tokens do not.

For `type: anthropic`, Coddy prices prompt cache writes at 1.25 times the input rate for five minutes and twice the input rate for one hour. At $2 per million input tokens, writing 100,000 tokens costs $0.25 or $0.40 respectively. Cache reads use the cached-input rate. Both reads and writes already count toward input.

Leave `cache_ttl` unset or use `5m` for the default. Set `cache_ttl: 1h` on the provider if you often return to the same conversation after more than five minutes. Coddy requests that lifetime for both the system prompt and the conversation prefix. If the provider reports only the total number of tokens written, Coddy uses the requested lifetime. Older records without write counts still use the ordinary input rate.


The **⋯** menu contains export and statistics settings. On a phone, filters, statistics settings opened from this menu and the first-import prompt open in bottom sheets. **Export CSV** exports daily counters for the current filters and time zone. **Export JSON** exports the filtered report, retained lifetime summary and warnings. An unavailable reading is an empty CSV cell or JSON `null`.

## Provider limits

The **Limits** tab lists every configured provider, including providers that have not served a chat. It shows every reported quota window, used and remaining counters, reset times, request rates, cooldowns, wallet balance and model restrictions. Missing fields stay absent. Providers without a supported usage source, disabled usage reads and failed requests have separate notices. A failed refresh keeps the last snapshot marked stale.

For [OpenCode Go](opencode.md#usage-limits), the three bars show the percentage used and the reset time for the five-hour, weekly and monthly limits.

These are current account limits, independent of the overview's period, project, model and source filters. For a NeuralDeep account, the reported Kimi subscription windows are included alongside the hub's own quota windows. The page reads them every 30 seconds while visible; **Refresh** requests an update through the same server cache and pacing rules as the chat's usage panel. In swarm mode, limits remain grouped by node and provider. Identical provider names on different nodes are separate accounts; their quotas are not added together. A node that cannot answer remains visible with an error.

![Provider account limits](../assets/statistics/statistics-limits-dark-1280.png)

*Quota windows and availability for every configured provider.*

## Swarm summary

In a swarm environment, select **Whole swarm** or a particular node. Each node summarizes its own journal under the filters asked for, so what crosses the network is counters rather than a history; the relay merges those summaries by persistent dataset identity and derives distinct chats, daily peaks and streaks from the merged days. A node reached by several routes through a ring contributes once. The relay lays every node out on the calendar it was asked for, so a node with a time zone of its own still falls on the fleet's days. The summary names offline, outdated or unreachable nodes whose data could not be read. Their histories remain on those nodes; the relay does not copy them into a second permanent store. For direct node reports, the **Filters** sheet includes the **Currency** select. Aggregate `GET /swarm/statistics` reports stay in USD because the relay response has no shared display-currency or exchange-rate settings.

The initial import dialog also covers reachable nodes in a swarm summary. The browser starts imports through their authenticated mounts and combines their progress. Time zone overrides, prices and cleanup remain settings of each node.

![How usage reaches the statistics page](../assets/diagrams/statistics-history.png)

*Collection, retained history and the swarm summary share the same event identities.*

## HTTP API

`GET /coddy/statistics` returns the filtered report, retained lifetime summary, settings and installed-skill count. Query parameters are `timezone`, `from`, `to`, `project`, `provider`, `model`, `source` and `cwd`. Dates use `YYYY-MM-DD`, with both endpoints included. A request that names a `timezone` is laid out in it; one that names none gets the zone saved on the server, and a relay relies on that difference to put its nodes on one calendar.

`GET /coddy/statistics/export?format=csv|json` exports the same filtered report. `PUT /coddy/statistics/settings` accepts `enabled`, `timezone`, display `currency` (`USD` or `RUB`, default `USD`), positive `usdToRub` rate (default `90`) and a `prices` map keyed by model id or `provider/model`. Each price has `input`, `output` and `cached` rates per million tokens and optional `currency` (`USD` or `RUB`, default `USD`). RUB tariffs convert to canonical USD for accounting; only the displayed estimate uses the selected currency. A field the body does not name keeps its value, an empty `prices` object drops every custom tariff, and a tariff without `cached` prices cached input at the input rate, as the catalog does. `POST /coddy/statistics/import` accepts `{"action":"start"}` or `{"action":"skip"}` and returns import progress with status 202. `DELETE /coddy/statistics?keep=none|day|week|month` clears counters. These routes use the ordinary HTTP credentials.

`GET /swarm/statistics` serves the merged report on a relay, with the same report filters and an optional `node` dataset id. `raw=1` includes the deduplicated events for another relay. Unavailable nodes appear in `warnings`.
