Feature: Delegate to a named workspace project
  @tool
  Scenario: A parent selects an attached project for its child
    Given a spawn runtime that records the selected project
    When the parent delegates to project "backend"
    Then the runtime receives project "backend"

  @child
  Scenario: A child works in an attached project
    Given a parent with an attached workspace project "backend"
    When the parent delegates to "backend"
    Then the child session works in the attached project
