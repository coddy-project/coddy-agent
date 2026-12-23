Feature: ACP-backed subagent admission

  Scenario: A local agent cannot take a read-only delegation
    Given a parent with a configured ACP model
    When the parent chooses that model for the explore subagent
    Then the delegation is refused before starting a child
    And the general subagent can still run on that model
