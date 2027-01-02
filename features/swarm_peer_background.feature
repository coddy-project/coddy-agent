Feature: Background peer evaluation through a parent join
  Scenario Outline: A later turn collects or stops a remote script
    Given an agent joined to a first parent relay
    When the agent dispatches a remote script in the background without a wake
    And a second parent becomes available
    Then the script reaches only the originally selected parent
    And the background task hides the script code
    When the next turn chooses to "<action>" the task by ID
    Then the pool records the task as "<status>"
    And the evaluation never reaches the second parent

    Examples:
      | action  | status    |
      | collect | succeeded |
      | stop    | stopped   |
