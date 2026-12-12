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
