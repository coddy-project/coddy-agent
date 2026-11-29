Feature: Cancel a pending NeuralDeep device sign-in without signing out
  Scenario: Approval after cancellation leaves the existing credential in place
    Given a pending NeuralDeep device login for a row with a managed key
    When I cancel that NeuralDeep device login over REST
    And the NeuralDeep confirmation arrives afterwards
    Then the existing managed NeuralDeep key is unchanged
