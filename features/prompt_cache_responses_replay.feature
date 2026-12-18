Feature: Lossless Responses API replay across agent turns
  An OpenAI Responses model can resume from ordered output items without
  reconstructing the assistant message or running the tool again.

  Scenario: Static instructions preserve append-only runtime items across reload
    Given a Coddy HTTP session with lossless replay and static Responses instructions
    And the session has an active checklist and a running task
    When the user asks the agent to write a marker
    Then the continuation preserves the first runtime item and the original tool exchange
    When the session is unloaded and a completed background task wakes it
    And the user sends a follow-up
    Then both requests preserve the original runtime and tool exchange with static instructions

  Scenario: A background wake and the next user turn replay the same tool exchange
    Given a Coddy HTTP session backed by a scripted OpenAI Responses model
    When the user asks the agent to write a marker
    Then the tool runs and its continuation replays the original commentary, reasoning and call
    When the session is unloaded and a completed background task wakes it
    And the user sends a follow-up
    Then both turns preserve the same provider input prefix without running the tool again

  Scenario: Opening a worktree and toggling the Web UI preference preserve ordered replay with dynamic instructions
    Given a Coddy HTTP session in a repository with an existing worktree
    When the user enables Worktree and the agent opens the linked checkout
    And the session is unloaded and a completed background task wakes it
    And the user sends a follow-up
    Then the workspace changes without changing the provider input prefix or losing ordered replay

  Scenario Outline: A compatible linked checkout appends workspace and runtime changes to a static prefix
    Given a Coddy HTTP session in a repository with an existing worktree and static Responses instructions
    And both checkouts have the same project instructions
    And the session has an active checklist and a running task
    When the <client> client asks the agent to open the linked checkout
    And the running task finishes and the checklist is completed
    And the session is unloaded and a completed background task wakes it
    And the checklist is cleared
    And the <client> client sends a follow-up
    Then each request keeps the original prefix and appends only the changed runtime groups

    Examples:
      | client             |
      | Web UI Worktree    |
      | neutral HTTP       |

  Scenario: Changing the Web UI Worktree preference starts a fresh static runtime checkpoint
    Given a Coddy HTTP session in a repository with an existing worktree and static Responses instructions
    When the Web UI Worktree client asks the agent to open the linked checkout
    And the session is unloaded and a completed background task wakes it
    And the Web UI client turns off Worktree and sends a follow-up
    Then the follow-up starts a fresh runtime checkpoint in the linked checkout

  Scenario: A linked checkout with different project instructions starts a fresh static runtime checkpoint
    Given a Coddy HTTP session in a repository with an existing worktree and static Responses instructions
    And the linked checkout has different project instructions
    When the neutral HTTP client asks the agent to open the linked checkout
    Then the continuation uses the new project instructions and a fresh runtime checkpoint

  Scenario: Only an extension command that runs the model changes the HTTP wake profile
    Given a Coddy HTTP session in a repository with an existing worktree
    And installed extension commands that return a notice and a prompt
    When the user enables Worktree and the agent opens the linked checkout
    And the neutral HTTP client runs the notice command
    And the session is unloaded and a completed background task wakes it
    Then the wake keeps the Web UI profile and Worktree preference
    When the neutral HTTP client runs the prompt command
    And the session is unloaded and a completed background task wakes it
    Then the prompt command and wake use the neutral profile while staying in the linked checkout

  Scenario: Trusted user hooks govern new tool calls without disabling ordered replay
    Given an ordinary Coddy HTTP session with lossless replay and trusted user hooks
    When the user starts a turn that calls the hooked tools
    Then the tools honor the denial, rewritten input and external result
    When the user follows up after the session is reloaded
    Then the provider receives the original items and paired results without rerunning the tools
    When the user follows up after the hook policy changes
    Then the provider receives a fresh runtime checkpoint without old opaque items
