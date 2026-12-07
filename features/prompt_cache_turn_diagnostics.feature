Feature: Codex prompt cache diagnostics across user turns
  Scenario: Compare a new user turn with the last eligible request of the preceding turn
    Given an offline Codex backend and debug cache diagnostics
    When the first user turn sends two requests
    And a second user turn extends the conversation with the same instructions and tools
    Then its first request reports the matching prefix against the last request of the first turn
    When the third user turn changes the leading developer message
    Then the diagnostic reports a change at the first input item, not in top-level instructions
    When the fourth user turn changes the tools and request options
    Then the diagnostic reports both changes separately from the input prefix
