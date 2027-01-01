Feature: run_evals_tool evaluates JavaScript orchestration in one model tool call
  The eval tool runs the asynchronous function body the model sends in code. Inside
  it, tools.call invokes tools by their session names. Local tools return strings;
  MCP text that is JSON becomes the parsed value.
  parallelMap maps items with a bounded number of workers. The model is not asked
  again for the calls the script makes. By default the final return value comes back
  as JSON. A foreground computer action can also attach a frame.

  Scenario: A background script returns a task ID and leaves its result in the task
    Given a session in "agent" with eval MCP servers "alpha" and "beta"
    And a scripted model that starts the two-server workflow in the background
    When I run the agent prompt
    Then the model receives a task ID and the task holds the final aggregate JSON
    And the model was asked exactly twice

  @computeruse
  Scenario Outline: A private desktop frame reaches only the model through <tool>
    Given a multimodal agent with a private desktop using <tool>
    When I run the agent prompt
    Then the next model request contains the screen and the action coordinates
    And no desktop frame is kept by the chat

    Examples:
      | tool           |
      | computer_use   |
      | run_evals_tool |

  @computeruse
  Scenario: An approved sequence shows the model the final screen
    Given a multimodal agent with a simulated desktop
    And a scripted model that moves and clicks through an eval
    When I run the agent prompt
    Then the next model request contains the screen and the action coordinates

  Scenario Outline: An eval combines calls on two MCP servers in <context>
    Given a session in "<context>" with eval MCP servers "alpha" and "beta"
    And a scripted model that runs the two-server eval workflow and then answers
    When I run the agent prompt
    Then the model was offered the tool "run_evals_tool"
    And the eval tool offers an optional task description
    And the eval called the alpha and beta MCP tools with dependent arguments
    And the eval took the active branch and skipped the fallback tool
    And parallelMap reached concurrency 2 and never exceeded it
    And the second model request carries only the final aggregate JSON for the eval call
    And the model was asked exactly twice

    Examples:
      | context |
      | agent   |
      | plan    |
      | ask     |
      | explore |

  Scenario Outline: An eval follows an MCP resource link in <context>
    Given a session in "<context>" with eval MCP servers "alpha" and "beta"
    And a scripted model that reads a linked resource and looks up its plan in one eval
    When I run the agent prompt
    Then the second model request carries only the linked plan summary
    And the model was asked exactly twice

    Examples:
      | context |
      | agent   |
      | plan    |
      | ask     |
      | explore |

  Scenario Outline: An eval reads an approved HTTP origin in <mode> mode
    Given a session in "<mode>" mode with an approved HTTP origin
    And a scripted model that fetches a report in one eval
    When I run the agent prompt
    Then the model was offered the tool "http_request"
    And the second model request carries only the fetched report summary
    And the model was asked exactly twice

    Examples:
      | mode |
      | ask  |
      | plan |

  Scenario: A script saves a response using session permissions without an MCP server
    Given a session in "agent" mode with an approved HTTP origin
    And a scripted model that fetches, saves and reads a report in one eval
    When I run the agent prompt
    Then the second model request carries only the saved report summary
    And the model was asked exactly twice
