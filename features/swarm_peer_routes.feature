Feature: A joined agent can run a script on a sibling or a descendant
  Scenario: Only the upper tier can reach across the relay boundary
    Given an upper agent and a lower relay with its own agent
    When the upper agent lists its peers
    Then the upper agent sees the route lower/leaf without connection details
    When the upper agent submits a script to lower/leaf
    Then only the leaf receives the script and its own credential
    And a lower agent cannot list or address the upper agent
