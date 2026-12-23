Feature: API 3 messenger extension channel
  A messenger backend can stay in a long channel.serve call, deliver an
  incoming chat message to Coddy and receive the agent's answer through the
  host's channel.send operation.

  Scenario: A Go WASM backend carries a messenger turn
    Given an enabled API 3 messenger extension with a Go WASM backend
    And a session manager whose agent answers "hello from Coddy"
    When the messenger service delivers an incoming message
    Then the agent answer is sent back through the WASM backend
    And the conversation uses a stable extension session

  Scenario: An adapter checks admission and asks for help without a turn
    Given a session manager whose agent answers "unexpected"
    When a messenger checks an allowed and a denied peer and requests help and start
    Then no messenger session or model turn exists

  Scenario: An administrator resumes and reads a session before access is revoked
    Given a session manager whose agent answers "continued"
    When an administrator resumes a web session, reads page 0 and continues the conversation
    Then revoking resume_all blocks its history and stops using that session

  Scenario: An administrator switches sessions during a messenger turn
    Given a session manager whose agent answers "finished"
    When the administrator resumes a web session before the messenger turn finishes
    Then the old answer stays out of the chat and the next message goes to the web session
