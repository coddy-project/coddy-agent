Feature: Unsent messages belong to the chat or folder where they were written
  Scenario: Come back to a new chat through History
    Then the folder plus restores its draft and files after visiting another chat
    And a first chat starts in the home directory and its plus restores files
    And the first send uses the home directory and consumes its draft

  Scenario: Switch between existing chats
    Then each chat keeps its own unsent text and files

  Scenario: Recall sent messages in the active chat
    Then arrows recall sent messages in order without sending
