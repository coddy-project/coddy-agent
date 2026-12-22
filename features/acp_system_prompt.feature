Feature: An operator appends system instructions to an ACP session
  Scenario: Only the configured instructions go to ACP session setup
    Given an ACP agent that supports system prompts and an explicit provider system prompt
    When Coddy sends a user message with its own system instructions in the local context
    Then the ACP session opens with the configured prompt in append mode
    And the ACP prompt request carries only the user message
