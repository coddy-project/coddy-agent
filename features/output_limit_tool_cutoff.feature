Feature: A tool call cut off by the model's output limit is reported without replay

  Scenario: A cut-off write is reported with the request's output limit
    Given a model whose first step is a write call cut off at the output limit
    And an agent with no step limit configured
    And the model's output limit is 4096
    When the user sends a prompt
    Then the turn ends with the model's answer
    And the file the cut-off call was writing does not exist
    And the second request asked the model to make the call again in smaller pieces
    And the cut-off call was saved as failed with output limit 4096
    When the user sends another prompt
    Then no request after the cutoff carries the failed call or its display text
