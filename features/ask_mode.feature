Feature: Ask mode offers enabled MCP tools and restricts built-ins
  Ask mode offers built-ins for repository and web research, tool scripts,
  and the enabled tools on connected MCP servers. A hidden built-in call,
  such as a write echoed from a previous agent turn, is refused before it runs.

  Scenario: Without connected MCP servers the model is offered only Ask built-ins
    Given a coddy session in "ask" mode
    And a model that answers directly
    When the user asks a question
    Then the model was offered only Ask built-ins
    And the turn ends with the model's answer

  Scenario: The model calls an enabled MCP tool in ask mode
    Given a coddy session in "ask" mode
    And an enabled MCP tool on a connected server
    And a model that requests the MCP tool once, then answers
    When the user asks a question
    Then the model was offered the MCP tool
    And the model receives the MCP tool result
    And the turn ends with the model's answer

  Scenario: A hidden tool call is refused instead of executed
    Given a coddy session in "ask" mode
    And a model that requests the "write" tool once, then answers
    When the user asks a question
    Then the file is not written
    And the tool call is answered with the ask-mode refusal
    And the turn ends with the model's answer

  Scenario: The same call in agent mode writes the file
    Given a coddy session in "agent" mode
    And a model that requests the "write" tool once, then answers
    When the user asks a question
    Then the file is written
    And the turn ends with the model's answer
