Feature: Portable session archives on the console
  Scenario: Export a chat and append its messages to another chat
    Given a console ready to exchange archives
    When I enter "archive round-trip marker"
    And the agent finishes its turn
    And I enter "/export team.zip"
    Then the console displays "Exported session archive"
    When I enter "/new"
    Then the console displays "Started new session"
    When I enter "/import team.zip"
    Then the console displays "Imported session archive"
    And the console displays "archive round-trip marker"
    When I remember the active chat
    And I enter "/import -p ./restored team.zip"
    Then the console reports the new chat without switching to it
    When I resume the restored chat by ID
    Then the console displays "archive round-trip marker"
