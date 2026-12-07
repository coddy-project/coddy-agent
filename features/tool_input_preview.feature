Feature: Live tool argument previews
  Scenario: A command preview grows before permission is requested
    When the model streams a shell command in two fragments
    Then the pending tool row receives cumulative previews before the permission prompt
    And the permission prompt still receives the full arguments
