Feature: Workspace group
  Scenario: Save and resolve a workspace group
    Given a primary project and another git repository
    When I save a group containing a branch of the other repository
    And I load and resolve the group
    Then the folder uses its branch worktree and the saved folder keeps its original path

  Scenario: Keep a project when its last additional folder is removed
    Given a saved project with just the primary folder
    When I add and then remove a second folder
    And I load and resolve the group
    Then the primary folder alone keeps the project identity and description
