Feature: Context protection for tool results
  Paging a large file, running wide searches or listing folders would otherwise
  pin every result in the LLM context forever. Unmarked read/grep results are
  collapsed to short placeholders when building the request, while the model keeps
  the ones it marks as useful. The listings of glob, print_tree, websearch and
  webfetch go by whole steps: the latest steps keep theirs, older steps are
  collapsed. Tool output is also capped by a per-tool line limit. The persisted
  transcript always keeps every result in full.

  Age eviction waits until the conversation needs the room: a placeholder that
  appears mid-history invalidates every token the provider cached behind it, so a
  short session keeps its read, grep and listing results. Optional command
  previews are fixed from the first request that carries the result.

  Scenario: A short conversation reaches the model with every result intact
    Given a workspace file "big.go" with 30 numbered lines
    And result eviction starts at 50 percent of the context window
    When the model reads page 1, reads page 2, reads page 3, then answers
    Then the next LLM request keeps all three pages verbatim

  Scenario: A marked read page survives while unmarked pages are evicted
    Given a workspace file "big.go" with 30 numbered lines
    When the model reads page 1, reads page 2, marks page 2 as useful, reads page 3, then answers
    Then the next LLM request keeps page 2 verbatim
    And the next LLM request replaces page 1 and page 3 with placeholders
    And the next LLM request has one tool result per tool call
    And the persisted transcript still contains all three pages in full

  Scenario: A marked grep result survives while an unmarked one is evicted
    Given a workspace with files matching "alphaMATCH" and "betaMATCH"
    When the model greps for "alphaMATCH", greps for "betaMATCH", marks the "alphaMATCH" search as useful, then answers
    Then the next LLM request keeps the "alphaMATCH" results verbatim
    And the next LLM request replaces the "betaMATCH" results with a placeholder
    And the persisted transcript still contains both grep results in full

  Scenario: Old directory listings collapse, the latest steps survive
    Given a workspace with 7 folders of 40 files each
    And listing results are kept for the last 3 steps that hold one
    When the model lists each folder in its own step, with a glob and a tree each, then answers
    Then the next LLM request replaces the listings of the first 4 steps with placeholders
    And the next LLM request keeps the listings of the last 3 steps verbatim
    And the next LLM request has one tool result per tool call
    And the persisted transcript still contains every listing in full

  Scenario: Command recovery appends a result without rewriting the preview
    Given command previews are enabled and a command produces a large result
    When the model requests the retained output using the first preview
    Then keep_result appends the output without changing the preview or rerunning the command
    And the next LLM request has one tool result per tool call

  Scenario: Compaction reads a missing command detail without changing the cached prefix
    Given command previews are enabled and a command produces a large result
    When Coddy summarizes the turn with command restoration enabled
    Then only the summary instruction includes the missing command detail

  Scenario: A wide grep result is capped by the tool output limit
    Given a workspace file "dups.txt" with 300 lines matching "dup"
    And the grep output limit is 5 lines
    When the model greps for "dup"
    Then the grep result shows at most 5 matching lines
    And the grep result ends with a truncation marker
