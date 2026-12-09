Feature: Lossless Responses API replay across agent turns
  An OpenAI Responses model can resume from ordered output items without
  reconstructing the assistant message or running the tool again.

  Scenario: A background wake and the next user turn replay the same tool exchange
    Given a Coddy HTTP session backed by a scripted OpenAI Responses model
    When the user asks the agent to write a marker
    Then the tool runs and its continuation replays the original commentary, reasoning and call
    When the session is unloaded and a completed background task wakes it
    And the user sends a follow-up
    Then both turns preserve the same provider input prefix without running the tool again

  Scenario: Opening a worktree and toggling the Web UI preference preserve ordered replay
    Given a Coddy HTTP session in a repository with an existing worktree
    When the user enables Worktree and the agent opens the linked checkout
    And the session is unloaded and a completed background task wakes it
    And the user sends a follow-up
    Then the workspace changes without changing the provider input prefix or losing ordered replay
