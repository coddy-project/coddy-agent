Feature: Project groups in new chats and History

  Scenario: Choose a saved group for a new conversation
    Then an explicitly loaded group is applied after the folder and branch and before the first prompt

  Scenario: Create a project and send the first message
    Then the first chat saves a new project and appears under its ID in History

  Scenario: Reopen a selected project
    Then the editor offers three storage icons and Apply for the current chat

  Scenario: Look up a project setting while editing
    Then the project title links to the project guide without leaving the editor

  Scenario: Chats in the same folder can belong to different projects
    Then History filters and groups chats by the project selected at creation

  Scenario: Open History before the saved projects arrive
    Then History shows the new chat button before the saved projects arrive

  Scenario: Start a new chat from a project
    Then History starts a new chat only from a saved project heading

  Scenario: Browse long groups without expanding the whole history
    Then History reveals ten more chats in just the chosen group
    And Folder shows off-page paths before scrolling and opens them on demand

  Scenario: Start a project with just the primary folder
    Then a named project can be applied with just the primary folder
    And the first message saves and binds a project with only the primary folder

  Scenario: Change project access from an existing chat
    Then the project button edits saved folder permissions from an existing chat
