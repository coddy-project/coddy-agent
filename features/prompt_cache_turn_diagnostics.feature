Feature: Codex prompt cache diagnostics across main turns
  Scenario: Compare adjacent user turns and background wakes
    Given an offline Codex backend and debug cache diagnostics
    When the first user turn sends two requests
    And a background wake extends the conversation with the same instructions and tools
    Then its first request reports a user-to-wake comparison against the last request of the first turn
    When the next user turn changes the leading developer message
    Then the wake-to-user comparison reports a change at the first input item, not in top-level instructions
    When another user turn changes the tools and request options
    Then the diagnostic reports both changes separately from the input prefix
