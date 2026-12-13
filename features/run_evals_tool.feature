Feature: run_evals_tool evaluates JavaScript orchestration in one model tool call
  The eval tool runs the asynchronous function body the model sends in code. Inside
  it, tools.call invokes connected tools by their ordinary namespaced names; a text
  result that is JSON becomes the parsed value, while any other text stays a string.
  parallelMap maps items with a bounded number of workers. The model is not asked
  again for the calls the script makes: only the eval's final return value, encoded
  as JSON, comes back as the tool result.

  Scenario: An eval combines dependent, conditional and parallel calls on two MCP servers
    Given an agent session with eval MCP servers "alpha" and "beta"
    And a scripted model that runs the two-server eval workflow and then answers
    When I run the agent prompt
    Then the model was offered the tool "run_evals_tool"
    And the eval called the alpha and beta MCP tools with dependent arguments
    And the eval took the active branch and skipped the fallback tool
    And parallelMap reached concurrency 2 and never exceeded it
    And the second model request carries only the final aggregate JSON for the eval call
    And the model was asked exactly twice
