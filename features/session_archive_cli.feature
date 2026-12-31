Feature: Portable session archives from the CLI
  Scenario: Export a stored session and import the ZIP into a different folder
    Given a sessions root holding the session "sess_archive" with 1 completed exchanges
    And the shell runs in an empty output directory
    When I run coddy sessions export "sess_archive --format zip --out team.zip"
    Then the archive command succeeds
    And the file "team.zip" exists in the output directory
    When I import the archive into "./Team folder" before the path
    Then the imported session reports its project and continuation without starting a turn
