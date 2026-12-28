Feature: Codex Persistent mode
  A Persistent turn follows the model's continuation flag and uses local,
  cancellable tools under the session's usual permission and step limits.

  Scenario: A clock call and a progress message precede the final answer
    Given a Codex session with Persistent enabled
    When the model reads the clock and reports progress before finishing
    Then the next request answers the namespaced clock call
    And the model continues once after the progress message without another user prompt
    And the session ends on the final answer
