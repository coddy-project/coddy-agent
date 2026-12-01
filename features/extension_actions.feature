Feature: Extension actions and synchronous message transformation
  Extensions call tools with parameters, ask the user questions and transform
  assistant text through the same versioned backend ABI.

  Scenario: A backend calls an allowed tool with parameters
    Given an enabled extension allowed to call read
    When its backend calls read with a path parameter
    Then the tool result reaches the WASM backend

  Scenario: A backend asks the user and waits for the answer
    Given an enabled extension allowed to ask questions
    When its backend asks whether to continue
    Then the user's answer reaches the WASM backend

  Scenario: A backend transforms assistant text before persistence
    Given an enabled extension with a message transformer
    When assistant text passes through the transformer
    Then the transformed text is the one retained for every surface
