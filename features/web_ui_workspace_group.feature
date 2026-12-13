Feature: Project groups in new chats and History

  Scenario: Choose a saved group for a new conversation
    Then an explicitly loaded group is applied after the folder and branch and before the first prompt

  Scenario: Chats in the same folder can belong to different projects
    Then History filters and groups chats by the project selected at creation
