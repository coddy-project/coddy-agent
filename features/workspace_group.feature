Feature: Workspace group
  Scenario: Save and resolve a workspace group
    Given a primary project and another git repository
    When I save a group containing a branch of the other repository
    And I load and resolve the group
    Then the folder uses its branch worktree and the saved folder keeps its original path
