Feature: Session workspace group snapshot
  Scenario: An editor reopens a session with a different set of editor roots
    Given a saved workspace group with instructions and a writable repository
    When the operator starts a session with the saved group and an editor root
    And the saved group is forgotten and the client reopens without editor roots
    Then the original group remains and only its writable repository grants access

  Scenario: Resume a named project with just the primary folder
    Given a saved project named Catalog with no additional folders
    When the operator starts a session with just the saved project
    And the saved group is forgotten and the client reopens without editor roots
    Then the session keeps Catalog without additional access
