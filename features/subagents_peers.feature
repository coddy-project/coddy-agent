Feature: Live sibling coordination
  Scenario: General children on different models discover tasks and exchange peer messages
    Given a parent and two scripted general child models
    When the parent delegates two concurrent tasks to general children
    Then the parent model is not offered sibling tools
    And both children discover each other's task and exchange attributed messages and read the original attachments through sibling tools
