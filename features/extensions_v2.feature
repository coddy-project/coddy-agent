Feature: WASM backend extensions v2
  An operator installs a versioned package whose backend contributes an agent tool
  and a custom mode without changing the agent core.

  Scenario: A WASM tool runs in its contributed mode
    Given an enabled v2 extension with a WASM backend
    When its contributed tool is called through the tool registry
    Then the WASM response reaches the tool result
    And its custom mode is advertised alongside the built-in modes
