Feature: Restart a serving Coddy after an archive update
  Scenario: The dispatcher starts the verified replacement
    Given a Coddy archive replacement with a rollback backup
    When the replacement passes non-serving validation
    Then the next dispatcher start uses the replacement executable without a backup
