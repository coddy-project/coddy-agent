Feature: Session prompt history
  Scenario: Read a compact list of prompts from the whole conversation
    Given a session with two prompts separated by a tool result, a compaction, a wake, and a goal turn
    When I request the session's prompt history
    Then the response contains only these prompt previews in order:
      | turn | text                  |
      | 0    | ## Review the **API** |
      | 3    | Check the             |
