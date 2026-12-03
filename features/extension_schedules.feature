Feature: Scheduled WASM invocations without an agent
  An enabled extension declares a periodic backend operation that the scheduler
  invokes directly, without creating an LLM request or an agent turn.

  Scenario: A one-second schedule calls WASM repeatedly and stops cleanly
    Given an enabled extension with a one-second schedule
    When the scheduler daemon runs the extension schedule directly
    Then the WASM backend finishes at least two invocations
    And stopping the scheduler stops further invocations

  Scenario: Disabling a package withdraws its schedule
    Given an enabled extension with a one-second schedule
    When the scheduler daemon runs the extension schedule directly
    Then the WASM backend finishes at least two invocations
    When the extension package is disabled
    Then further invocations stop without stopping the scheduler
