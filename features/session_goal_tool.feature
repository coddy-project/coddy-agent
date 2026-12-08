Feature: The agent manages the session goal through a built-in tool
  The session_goal tool gives the model the same controls as /goal without
  starting a parallel turn. A set or resume waits for the current turn boundary,
  while pause and clear take effect immediately. Model and reasoning select the
  supervisor that checks the goal, not the model that works on it.

  Scenario: The agent sets, pauses, resumes, inspects and clears its goal
    Given a session whose worker and supervisor models offer reasoning levels
    When the agent sets a literal goal and pauses its kickoff
    Then the paused goal keeps its objective and chosen supervisor
    And the supervisor model did not do the worker's requests
    When the agent resumes the goal on another checker and reads it
    Then the resumed goal shows the new checker and completes
    When the agent clears the goal
    Then the session has no goal
