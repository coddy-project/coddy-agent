Feature: A phone follows the server without reading conversation content
  Scenario: A turn needs two decisions before it finishes
    Given a phone polling the protected attention endpoint
    When a turn starts on the server
    Then the phone sees "running"
    When the agent asks for permission
    Then the phone sees "permission"
    When the operator grants permission
    Then the phone sees "question"
    When the operator answers the question
    Then the phone sees "done"
