Feature: The HTTP gateway serves Ask mode end to end
  POST /v1/responses with model "ask" runs the ReAct loop with restricted built-ins,
  tool scripts, and any enabled MCP tools. A built-in write call is refused before it runs.
  These scenarios have no MCP server configured.

  Scenario: An ask turn reads the workspace and answers over SSE
    Given a coddy server backed by a streaming stub model that reads a file, then answers
    When a client sends a streaming "ask" prompt over POST /v1/responses
    Then the model was offered only Ask built-ins
    And the client received the answer over SSE with the file contents
    And the transcript reports the session in "ask" mode

  Scenario: A write the model emits in ask mode is refused before it runs
    Given a coddy server backed by a streaming stub model that writes a file, then answers
    When a client sends a streaming "ask" prompt over POST /v1/responses
    Then the workspace file was not written
    And the stream carries a cancelled tool call with the ask-mode refusal
    And the model was re-prompted with that refusal as the tool result

  Scenario: The same model in agent mode still writes the file
    Given a coddy server backed by a streaming stub model that writes a file, then answers
    When a client sends a streaming "agent" prompt over POST /v1/responses
    Then the workspace file was written
    And the model was offered the full agent tool set
    And the transcript reports the session in "agent" mode

  Scenario: Plan mode keeps its own tool set
    Given a coddy server backed by a streaming stub model that reads a file, then answers
    When a client sends a streaming "plan" prompt over POST /v1/responses
    Then the model was offered the plan tool set
    And the client received the answer over SSE with the file contents
    And the transcript reports the session in "plan" mode
