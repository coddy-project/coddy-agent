Feature: Editor-backed submissions
  Scenario: One editor answers a read during a single turn
    Given a workspace with a registered editor executor
    When the model reads the selected document during a submission
    Then the editor receives the disk preview and the model receives the editor result
    And the selection is absent from the saved conversation
