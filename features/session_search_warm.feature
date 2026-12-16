Feature: Prepare session search sidecars in the background
  Scenario: Working conversations are prepared before archived conversations
    Given a working conversation and an archived conversation
    When search sidecars are prepared
    Then the working conversation is prepared before the archived conversation
