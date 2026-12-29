Feature: Opt-in terminal layouts for portable panels
  Scenario: Work in a panel and return to the same conversation
    Given a console with a portable form and an unsent prompt
    When I switch to the full panel layout
    Then the panel replaces the transcript and prompt
    When I submit a literal command to the extension editor
    Then only the selected panel receives the text
    When I return to the standard console
    Then the transcript and unsent prompt are still present
