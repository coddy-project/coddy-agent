Feature: Manage a workspace group from the CLI
  Scenario: Save, show, and forget a project-bound group
    Given a project and a JSON workspace group
    When I set the workspace group from the JSON file
    Then the saved workspace group has the additional folder
    When I show the workspace group
    And I forget the workspace group
    Then the project has no saved workspace group
