Feature: Bounded summary merging in a long session
  Scenario: A large summary chain gets a time-bounded merge on the original prefix
    Given a session with a fixed first summary and two large summaries in the last request
    When compaction adds another block
    Then the merge keeps the original prefix and uses the remaining chain budget
    And the merge has a deadline within three minutes

  Scenario: Compaction makes progress when the original merge exceeds the output limit
    Given a cached summary chain whose first merge is cut off
    When the session is compacted
    Then a smaller group after the first summary is merged under the original deadline

  Scenario: A previous merge stays in the prefix while two newer blocks combine
    Given a cached chain with a prior merge and two fresh blocks
    When the session is compacted
    Then the two fresh blocks alone are replaced on the unchanged prefix
