Feature: WASM backend extensions v2
  An operator installs a versioned package whose backend contributes an agent tool
  and a custom mode without changing the agent core.

  Scenario: A WASM tool runs in its contributed mode
    Given an enabled v2 extension with a WASM backend
    When its contributed tool is called through the tool registry
    Then the WASM response reaches the tool result
    And its custom mode is advertised alongside the built-in modes

  Scenario: A Telnet extension channel reaches a Coddy session
    Given an enabled extension with a loopback Telnet channel
    When a client sends a prompt through that channel
    Then the WASM backend asks for a session prompt
    And the session answer returns over the same connection
