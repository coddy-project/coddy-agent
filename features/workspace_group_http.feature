Feature: Workspace groups over HTTP

  Scenario: Save a group and apply it to a draft session after choosing its folder
    Given a running coddy HTTP server
    And a workspace folder "primary" without git
    And a workspace folder "docs" without git
    When I GET the saved workspace group for "primary"
    Then the saved workspace group is empty
    When I save a workspace group for "primary" with folder "docs"
    Then the saved workspace group contains folder "docs"
    When I list saved workspace groups
    Then the saved workspace group is named "example" and exposes only its id and name
    When I GET the saved workspace group for "primary"
    Then the saved workspace group contains folder "docs"
    When I choose folder "primary" for a fresh session
    And I apply a session workspace group with folder "docs"
    Then the workspace context has a group with folder "docs"
    When I request the workspace preview for "primary"
    Then the workspace context has no group
    When I DELETE the saved workspace group for "primary"
    Then the saved workspace group is empty
    When I GET the saved workspace group for "primary"
    Then the saved workspace group is empty
    When I reload the session through its workspace context
    Then the workspace context has a group with folder "docs"
    And the context path points to folder "primary"
