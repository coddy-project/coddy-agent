Feature: Local Git operations through the agent registry
  Scenario Outline: Review and commit a file on a new branch
    Given a session repository using <backend>
    When the agent calls git_tool with {"action":"branch_create","branch":"topic/new"}
    And the agent calls git_tool with {"action":"switch","branch":"topic/new"}
    And the agent writes a file called note.txt
    And the agent calls git_tool with {"action":"status"}
    Then the Git result contains "note.txt"
    When the agent calls git_tool with {"action":"add","paths":["note.txt"]}
    And the agent calls git_tool with {"action":"diff","staged":true}
    Then the Git result contains "+hello"
    When the agent calls git_tool with {"action":"unstage","paths":["note.txt"]}
    And the agent calls git_tool with {"action":"diff","staged":true}
    Then the Git result is empty
    When the agent calls git_tool with {"action":"add","paths":["note.txt"]}
    And the agent calls git_tool with {"action":"commit","message":"Add note"}
    And the agent calls git_tool with {"action":"show"}
    Then the Git result contains "Add note"
    When the agent calls git_tool with {"action":"log","limit":1}
    Then the Git result contains "Add note"
    When the agent calls git_tool with {"action":"switch","branch":"main"}
    Then note.txt is absent from the checkout

    Examples:
      | backend |
      | git     |
      | go-git  |
