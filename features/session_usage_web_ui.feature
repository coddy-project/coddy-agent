Feature: Session token usage in the web UI
  A session's saved statistics and its live stream can overlap when a reader
  opens or reconnects to a running conversation.

  Scenario: Replayed usage does not count the same call twice
    Then the displayed session totals count each model call once on the post stream
    And the displayed session totals count each model call once on the relay stream

  Scenario: A reader reconnects after an old usage event left the relay
    Then the running relay refreshes the saved session totals
