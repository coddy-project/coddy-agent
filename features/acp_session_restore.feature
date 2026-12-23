Feature: Restore a persisted ACP conversation
  Scenario: An agent that supports resume receives only the new message
    Given a persisted ACP session with resume support
    When Coddy opens the conversation after an agent process restart
    Then the agent resumes its session without replaying the conversation

  Scenario: An agent that supports load receives only the new message
    Given a persisted ACP session with load support
    When Coddy opens the conversation after an agent process restart
    Then the agent loads its session without replaying the conversation
