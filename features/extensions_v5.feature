Feature: Portable extension views over HTTP
  Scenario: An approved view receives turns and input only for its own chat
    Given a loopback Coddy server with two chats
    When the operator uploads a portable counter extension
    Then the installed extension does not mount before approval
    When the operator approves and enables the installed digest
    Then both chats mount independent counters
    When a turn in the first chat reports 42 tokens
    And the browser changes its model and appearance preferences
    Then the original lease shows 42 tokens only in the first chat
    When the user presses the first chat's increment button
    Then only the first chat shows one increment
